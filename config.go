// Package baudtone converts signed linear mono PCM to and from serial data.
// Each modem owns its sample clocks. Calls are safe from concurrent goroutines.
package baudtone

import (
	"context"
	"errors"
	"math"
	"time"

	"baudtone/modulation/dpsk"
	"baudtone/modulation/qam"
	"baudtone/serial"
)

// Standard selects a fixed modem profile or Auto for V.8 negotiation.
// Capped V.32bis profiles also advertise lower rates.
type Standard uint8

// LinkMode selects an optional reliable byte stream above the physical modem.
type LinkMode uint8

const (
	NoLink LinkMode = iota // ordinary serial framing or raw bits
	V42                    // require LAPM
	V42bis                 // require LAPM and offer V.42bis compression
)

const (
	V21 Standard = iota + 1
	V23
	Bell103
	V22
	Bell212A
	V22bis
	V32
	V32At4800
	V32bis
	V32bisAt12000
	V32bisAt9600
	V32bisAt7200
	V32bisAt4800
	Auto // ITU-T V.8 data call negotiation
)

// V.32bis profiles advertise all supported rates up to the cap.
// The two legacy V.32 profiles never advertise the bis extension.
var v32Profiles = map[Standard]struct {
	name    string
	maxRate int
	bis     bool
}{
	V32:           {"v32", 9600, false},
	V32At4800:     {"v32-4800", 4800, false},
	V32bis:        {"v32bis", 14400, true},
	V32bisAt12000: {"v32bis-12000", 12000, true},
	V32bisAt9600:  {"v32bis-9600", 9600, true},
	V32bisAt7200:  {"v32bis-7200", 7200, true},
	V32bisAt4800:  {"v32bis-4800", 4800, true},
}

// String returns the profile name used by the CLI.
func (s Standard) String() string {
	switch s {
	case V21:
		return "v21"
	case V23:
		return "v23"
	case Bell103:
		return "bell103"
	case V22:
		return "v22"
	case Bell212A:
		return "bell212a"
	case V22bis:
		return "v22bis"
	case Auto:
		return "auto"
	}
	if profile, ok := v32Profiles[s]; ok {
		return profile.name
	}
	return "unknown"
}

// Role selects the local end of a call. A PCM pair needs opposite roles.
type Role uint8

const (
	Originate Role = iota
	Answer
)

// SerialConfig describes asynchronous byte framing. The default is 8N1.
type SerialConfig = serial.Config

// Serial8N1 selects eight data bits, no parity and one stop bit.
func Serial8N1() SerialConfig { return SerialConfig{DataBits: 8, StopBits: 1} }

// Serial7E1 selects seven data bits, even parity and one stop bit.
func Serial7E1() SerialConfig { return SerialConfig{DataBits: 7, Parity: serial.Even, StopBits: 1} }

// Serial7O1 selects seven data bits, odd parity and one stop bit.
func Serial7O1() SerialConfig { return SerialConfig{DataBits: 7, Parity: serial.Odd, StopBits: 1} }

// Serial8E1 selects eight data bits, even parity and one stop bit.
func Serial8E1() SerialConfig { return SerialConfig{DataBits: 8, Parity: serial.Even, StopBits: 1} }

// Serial8N2 selects eight data bits, no parity and two stop bits.
func Serial8N2() SerialConfig { return SerialConfig{DataBits: 8, StopBits: 2} }

// CarrierConfig sets the detection threshold and how long the signal must
// persist or disappear. Defaults are -42 dBm0, 20 ms acquisition and 60 ms loss.
type CarrierConfig struct {
	ThresholdDBm0 float64
	Acquire, Loss time.Duration
}

// TrainingConfig controls startup and recovery. Durations use the PCM clock.
type TrainingConfig struct {
	// AutoRetrain enables V.32bis retraining on sustained poor reception
	// or a peer's retrain request. Use LAPM for recovery of in-flight data.
	AutoRetrain bool
	// With WaitCarrier, queued data waits for carrier detection in addition to Lead.
	WaitCarrier   bool
	Lead, Timeout time.Duration
	// Immediate disables the initial mark preamble.
	Immediate bool
	// BypassHandshake sends scrambled marks followed by data after Lead,
	// without requiring a peer. Useful for simplex DPSK recordings.
	BypassHandshake bool
	// Optional silence and 2100 Hz answer tone before the answering carrier.
	// Bell 212A uses a 2 s default delay and its own 2225 Hz answer signal.
	AnswerDelay, AnswerTone time.Duration
	// GuardToneHz adds a 550 or 1800 Hz guard to the V.22 high channel.
	GuardToneHz int
}

// Config describes one modem. Standard is required. The default role is
// Originate with 8000 Hz mono audio, 8N1 serial framing and no link protocol.
// Auto and the V.32 family require duplex 8000 Hz audio.
type Config struct {
	Standard Standard
	// Standards restricts Auto to these profiles. A nil list offers V.32bis,
	// V.22bis and, without LAPM, V.23 and V.21.
	Standards       []Standard
	Link            LinkMode // V42 and V42bis require duplex 8N1 byte mode
	Role            Role
	SampleRate      int
	Serial          SerialConfig
	Carrier         CarrierConfig
	Training        TrainingConfig
	TxLevelDBm0     float64 // default -14
	TimingGain      float64 // fraction of measured edge error to correct; default 0.18
	ReverseChannels bool    // swap the two V.23 directions
	RawBits         bool    // use WriteBits and ReadBits instead of serial bytes
	BufferSize      int     // capacity of each data queue, default 8192 elements
}

// Audio provides paced, signed mono PCM. ReadPCM and WritePCM transfer
// whole blocks and can run concurrently. Close must unblock both directions.
type Audio interface {
	SampleRate() int
	ReadPCM(context.Context, []int16) error
	WritePCM(context.Context, []int16) error
	Close() error
}

var (
	ErrConfig       = errors.New("baudtone: invalid configuration")
	ErrClosed       = errors.New("baudtone: closed")
	ErrDisconnected = errors.New("baudtone: disconnected")
	ErrTimeout      = errors.New("baudtone: carrier timeout")
	ErrFull         = errors.New("baudtone: transmit queue full")
	ErrMode         = errors.New("baudtone: wrong stream mode")
)

// Channel describes either an FSK mark/space pair or a modulated carrier.
type Channel struct {
	Baud, BitRate        int
	Mark, Space, Carrier int
}

// Channels returns the local transmit and receive channel assignments.
// Auto initially uses the V.21 channels for call negotiation.
func (c Config) Channels() (tx, rx Channel, err error) {
	if c.Role > Answer || (c.ReverseChannels && c.Standard != V23) {
		err = ErrConfig
		return
	}
	switch c.Standard {
	case V21, Auto:
		tx = Channel{Baud: 300, Mark: 980, Space: 1180}
		rx = Channel{Baud: 300, Mark: 1650, Space: 1850}
	case V23:
		tx = Channel{Baud: 75, Mark: 390, Space: 450}
		rx = Channel{Baud: 1200, Mark: 1300, Space: 2100}
	case Bell103:
		tx = Channel{Baud: 300, Mark: 1270, Space: 1070}
		rx = Channel{Baud: 300, Mark: 2225, Space: 2025}
	case V22, Bell212A, V22bis:
		tx = Channel{Baud: dpsk.Baud, BitRate: dpsk.BitRate, Carrier: 1200}
		rx = Channel{Baud: dpsk.Baud, BitRate: dpsk.BitRate, Carrier: 2400}
		if c.Standard == V22bis {
			tx.BitRate, rx.BitRate = qam.BitRate, qam.BitRate
		}
	default:
		profile, ok := v32Profiles[c.Standard]
		if !ok {
			return tx, rx, ErrConfig
		}
		tx = Channel{Baud: 2400, BitRate: profile.maxRate, Carrier: 1800}
		rx = tx
	}
	if tx.Carrier == 0 {
		tx.BitRate, rx.BitRate = tx.Baud, rx.Baud
	}
	if (c.Role == Answer) != c.ReverseChannels {
		tx, rx = rx, tx
	}
	return
}

func (c *Config) defaults() error {
	if hz := c.Training.GuardToneHz; hz != 0 && ((c.Standard != V22 && c.Standard != V22bis) || (hz != 550 && hz != 1800)) {
		return ErrConfig
	}
	if c.TimingGain == 0 {
		c.TimingGain = 0.18
	}
	if !(c.TimingGain > 0 && c.TimingGain <= 1) {
		return ErrConfig
	}
	if c.SampleRate == 0 {
		c.SampleRate = 8000
	}
	_, isV32 := v32Profiles[c.Standard]
	if c.Standard == Auto {
		if err := c.initV8(); err != nil {
			return err
		}
	} else if c.Standards != nil {
		return ErrConfig
	}
	if c.Training.AutoRetrain && !v32Profiles[c.Standard].bis && c.Standard != Auto {
		return ErrConfig
	}
	if isV32 {
		if c.SampleRate != 8000 || c.Training.Immediate || c.Training.BypassHandshake {
			return ErrConfig
		}
		if c.Role == Answer && c.Training.AnswerTone == 0 {
			c.Training.AnswerTone = 3300 * time.Millisecond
		}
	}
	if c.Serial == (SerialConfig{}) {
		c.Serial = Serial8N1()
	}
	if c.Link != NoLink && (c.Link > V42bis || c.RawBits || c.Serial != Serial8N1() ||
		c.Training.BypassHandshake || c.Training.Immediate ||
		c.Standard != V22 && c.Standard != V22bis && c.Standard != Bell212A && !isV32 && c.Standard != Auto) {
		return ErrConfig
	}
	if c.BufferSize == 0 {
		c.BufferSize = 8192
	}
	if c.TxLevelDBm0 == 0 {
		c.TxLevelDBm0 = -14
	}
	if c.Carrier.ThresholdDBm0 == 0 {
		c.Carrier.ThresholdDBm0 = -42
	}
	if c.Carrier.Acquire == 0 {
		c.Carrier.Acquire = 20 * time.Millisecond
	}
	if c.Carrier.Loss == 0 {
		c.Carrier.Loss = 60 * time.Millisecond
	}
	if c.Training.Lead == 0 {
		c.Training.Lead = 100 * time.Millisecond
	}
	if c.Training.Immediate {
		c.Training.Lead = 0
	}
	if c.SampleRate < 8000 || c.SampleRate > 192000 || c.BufferSize < 1 || c.BufferSize > 1<<24 ||
		!c.Serial.Valid() || math.IsNaN(c.TxLevelDBm0) || c.TxLevelDBm0 < -90 || c.TxLevelDBm0 > 3 ||
		!(c.Carrier.ThresholdDBm0 >= -100 && c.Carrier.ThresholdDBm0 <= 3) {
		return ErrConfig
	}
	for _, d := range []time.Duration{c.Carrier.Acquire, c.Carrier.Loss, c.Training.Lead, c.Training.Timeout, c.Training.AnswerDelay, c.Training.AnswerTone} {
		if d < 0 || d > time.Hour {
			return ErrConfig
		}
	}
	return nil
}

func (c Config) samples(d time.Duration) uint64 {
	return uint64((d*time.Duration(c.SampleRate) + time.Second - 1) / time.Second)
}
