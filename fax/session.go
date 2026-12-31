// Package fax sends and receives Group 3 facsimiles over 8 kHz PCM or T.38.
//
// For TIFF files, use [Send] and [Receive] with a G.711 endpoint, or
// [SendT38] and [ReceiveT38] with a direct image/UDPTL endpoint.
// The Phone type in baudtone/sip implements both pairs of interfaces.
// Use [Config] to limit the negotiated modems, coding and error correction.
//
// For in-memory documents, start with [NewSender] or [NewReceiver].
// Either let [Session.Run] or [Session.RunT38] own the call, or drive it
// yourself using [Session.Transmit] and [Session.Receive] for PCM or
// [Session.T38] for individual relay messages.
package fax

import (
	"errors"
	"math"

	bt "baudtone"
	"baudtone/dsp"
	"baudtone/internal/hdlc"
	"baudtone/modulation/fsk"
	"baudtone/modulation/v17"
	"baudtone/modulation/v27ter"
	"baudtone/modulation/v29"
)

var (
	ErrTimeout  = errors.New("fax: peer timed out")
	ErrProtocol = errors.New("fax: unexpected T.30 response")
	ErrTraining = errors.New("fax: training failed")
	ErrPage     = errors.New("fax: page rejected or damaged")
)

const sampleRate = 8000

var controlChannel = fsk.Channel{Baud: 300, Mark: 1650, Space: 1850}

type phase uint8

const (
	waitDIS phase = iota
	ced
	control
	sendTCF
	sendPage
	waitDCS
	readTCF
	waitCFR
	readPage
	waitEnd
	waitMCF
	waitDCN
	renegotiate
	finish
	done
)

// Stats reports the current negotiation and cumulative counts for a call.
// BitRate is zero before a mode is selected. Modulation and Encoding can
// change on fallback or when pages use different resolutions.
type Stats struct {
	BitRate, Pages, Retries int
	Modulation              Modulation
	Encoding                Encoding
	ECM                     bool
	RetransmittedFrames     int // ECM image frames resent by this sender
}

// Config limits the modulation and image coding advertised by this endpoint.
// The zero value allows V.17, V.29 and V.27ter with MH, MR and ECM/MMR coding.
type Config struct {
	// 0 (automatic), 2400, 4800, 9600 or 14400. A sender may also select 7200 or 12000.
	MaxBitRate     int
	DisableV17     bool // Allow only V.29 and V.27ter.
	OneDimensional bool // Restrict coding to MH, independently of ECM.
	DisableECM     bool // Disable error correction and MMR coding.
}

// Session represents one T.30 call. Serialize all access to a session.
// For PCM, clock both directions continuously even though only one endpoint
// transmits a signal at a time. Create a new session for the next call.
type Session struct {
	config                       Config
	sender                       bool
	relay                        bool
	message                      [35]byte
	messageLen                   int
	pages                        []Page
	stats                        Stats
	mode                         int
	state, after                 phase
	ticks, delay, timeout, tries int
	err                          error
	tone                         dsp.Oscillator
	tx                           fsk.Transmitter
	rx                           fsk.Receiver
	frame                        hdlc.Receiver
	bits                         [768]byte
	pos, total                   int
	fastTx                       v27ter.Transmitter
	fastRx                       v27ter.Receiver
	qamTx                        v29.Transmitter
	qamRx                        v29.Receiver
	tcmTx                        v17.Transmitter
	tcmRx                        v17.Receiver
	zeros, longest, nbits, tail  int
	energy                       float64
	quiet                        int
	line                         scanLine
	row, linePos, minBits        int
	image                        imageRx
	fine                         bool
	ecm                          ecmBlock
	caps                         [3]byte
	end                          byte
}

// NewSender borrows the page rasters until Done.
func NewSender(pages []Page) (*Session, error) {
	return Config{}.NewSender(pages)
}

// NewSender validates the rate limit and borrows 1–64 pages until completion.
// Each page must have 1–5000 complete rows. Pages may differ in resolution.
func (c Config) NewSender(pages []Page) (*Session, error) {
	if c.MaxBitRate < 0 || c.MaxBitRate > 14400 || c.MaxBitRate%2400 != 0 {
		return nil, bt.ErrConfig
	}
	if len(pages) == 0 || len(pages) > maxPages {
		return nil, ErrDocument
	}
	for _, p := range pages {
		if !p.valid() {
			return nil, ErrDocument
		}
	}
	s := &Session{config: c, sender: true, pages: pages, rx: fsk.NewReceiver(sampleRate, controlChannel)}
	s.enter(waitDIS)
	return s, nil
}

// NewReceiver starts the answering side of a T.30 session.
func NewReceiver() *Session {
	s, _ := Config{}.NewReceiver()
	return s
}

// NewReceiver creates an answering session. Its rate cap must correspond
// to a modem family advertised by T.30: 2400, 4800, 9600 or 14400, or zero.
func (c Config) NewReceiver() (*Session, error) {
	if c.MaxBitRate != 0 && c.MaxBitRate != 2400 && c.MaxBitRate != 4800 && c.MaxBitRate != 9600 && c.MaxBitRate != 14400 {
		return nil, bt.ErrConfig
	}
	s := &Session{config: c, rx: fsk.NewReceiver(sampleRate, controlChannel)}
	s.enter(ced)
	return s, nil
}

// Stats returns the current negotiation and counters.
func (s *Session) Stats() Stats { return s.stats }

// Done reports protocol completion or failure. Check [Session.Err] for failure.
func (s *Session) Done() bool { return s.state == done || s.err != nil }

// Err reports a fax protocol or document error. When using a runner, also
// check its return value for transport and context errors.
func (s *Session) Err() error { return s.err }

// Pages returns the confirmed received pages, owned by this session.
// It returns nil on a sender. A failed transfer can have confirmed pages.
func (s *Session) Pages() []Page {
	if s.sender {
		return nil
	}
	return s.pages
}

func (s *Session) enter(p phase) {
	s.state, s.ticks, s.timeout = p, 0, 0
	s.frame = hdlc.Receiver{}
	switch p {
	case waitDIS:
		s.timeout = 35 * sampleRate
	case waitDCS, waitMCF, waitEnd, waitCFR:
		s.timeout = 6 * sampleRate
	case waitDCN:
		s.timeout = 10 * sampleRate
	case readTCF, readPage:
		s.startReceive()
	case sendPage, sendTCF:
		s.startTransmit()
	}
}

func (s *Session) retry(reason error) {
	if reason == ErrTraining && s.state == waitCFR && s.choose(s.mode+1) {
		s.stats.Retries++
		s.tries = 0
		s.command(dcs, sendTCF)
		return
	}
	if s.tries >= 3 {
		s.err = reason
		return
	}
	s.tries++
	s.stats.Retries++
	switch s.state {
	case readTCF:
		s.command(ftt, waitDCS)
	case waitDCS:
		s.command(dis, waitDCS)
	case waitMCF:
		if s.stats.ECM {
			s.command(pps, waitMCF)
		} else if reason == ErrPage {
			s.command(dcs, sendTCF)
		} else {
			s.command(s.end, waitMCF)
		}
	case waitCFR:
		s.command(dcs, sendTCF)
	default:
		s.err = reason
	}
}

func (s *Session) advance(samples int) bool {
	if s.Done() {
		return false
	}
	if s.delay > 0 {
		s.delay = max(0, s.delay-samples)
		return false
	}
	s.ticks += samples
	if s.timeout != 0 && s.ticks > s.timeout {
		s.retry(ErrTimeout)
		return false
	}
	return true
}

func (s *Session) transmit() int16 {
	if !s.advance(1) {
		return 0
	}
	switch s.state {
	case waitDIS:
		// CNG: 500 ms on, 3 seconds off.
		if s.stats.Pages == 0 && s.ticks%28000 < 4000 {
			return dsp.Clip(5200 * s.tone.Next(2*math.Pi*1100/sampleRate))
		}
	case ced:
		if s.ticks >= sampleRate*3 {
			s.command(dis, waitDCS)
			s.delay = sampleRate * 75 / 1000
		} else if s.ticks > sampleRate/5 {
			return dsp.Clip(5200 * s.tone.Next(2*math.Pi*2100/sampleRate))
		}
	case control:
		if s.ticks > (s.total*sampleRate+299)/300 {
			s.enter(s.after)
			return 0
		}
		return s.tx.Next(s.controlBit)
	case renegotiate:
		s.command(dis, waitDCS)
	case sendTCF, sendPage:
		if s.tail >= 128 && (s.stats.Modulation != V17 || s.tail >= 192) {
			s.endBurst()
			return 0
		}
		switch s.stats.Modulation {
		case V17:
			return s.tcmTx.Next(s.dataBit)
		case V29:
			return s.qamTx.Next(s.dataBit)
		default:
			return s.fastTx.Next(s.dataBit)
		}
	case finish:
		if s.ticks > sampleRate/4 {
			s.enter(done)
		}
	}
	return 0
}

// Transmit fills dst with 8 kHz signed mono PCM, producing silence while
// listening. The number of samples advances the T.30 timers.
func (s *Session) Transmit(dst []int16) {
	for i := range dst {
		dst[i] = s.transmit()
	}
}

// Receive processes an arbitrary block of mono 8 kHz samples.
func (s *Session) Receive(src []int16) {
	for _, x := range src {
		if s.Done() {
			return
		}
		switch s.state {
		case readTCF, readPage:
			switch s.stats.Modulation {
			case V17:
				s.tcmRx.Push(x, s.dataReceived)
			case V29:
				s.qamRx.Push(x, s.dataReceived)
			default:
				s.fastRx.Push(x, s.dataReceived)
			}
			v := float64(x)
			s.energy += .05 * (v*v - s.energy)
			if s.nbits == 0 {
				// A lost CFR or MCF causes a repeat of the last V.21
				// command instead of the expected fast carrier.
				if s.state == readPage {
					s.receiveControl(x)
				}
				continue
			}
			if s.state == readPage {
				s.timeout = 30 * 60 * sampleRate
				// A single erased 20 ms RTP packet is recoverable with ECM.
				// Wait for sustained silence before declaring carrier loss.
				if s.energy < 10000 {
					s.quiet++
				} else {
					s.quiet = 0
				}
				if s.image.eols >= 6 || s.ecm.rcp || s.quiet >= sampleRate/40 {
					s.enter(waitEnd)
				}
			} else if s.energy < 10000 {
				s.checkTraining()
			}
		case waitDIS, waitDCS, waitMCF, waitEnd, waitCFR, waitDCN:
			s.receiveControl(x)
		}
	}
}
