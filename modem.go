package baudtone

import (
	"slices"
	"sync"
	"time"

	"baudtone/dsp"
	"baudtone/modulation/fsk"
	"baudtone/modulation/v32"
	"baudtone/serial"
	"baudtone/v42"
)

// Modem is a nonblocking, sample-driven endpoint. Methods are safe for
// concurrent use. Keep feeding both PCM directions during training and
// while idle on a connected call. No method retains a caller's buffer.
type Modem interface {
	// Config returns settings with defaults applied. See Stats for negotiated rates.
	Config() Config
	// Start is optional. A write or PCM transfer starts an idle modem.
	Start() error
	// Receive decodes signed mono samples at the configured sample rate.
	Receive([]int16) error
	// Transmit fills the entire block, including training or idle samples.
	Transmit([]int16) error
	// Write queues bytes. On ErrFull, retry only the unaccepted suffix.
	Write([]byte) (int, error)
	// TxIdle also waits for remote acknowledgment when LAPM is enabled.
	TxIdle() bool
	// ReadAvailable returns (0, nil) for an empty queue on a live line.
	ReadAvailable([]byte) (int, error)
	// Raw mode represents a bit as one byte, either 0 or 1.
	WriteBits([]byte) (int, error)
	// ReadBits copies available unpacked bits. Byte mode returns ErrMode.
	ReadBits([]byte) (int, error)
	// SendBreak queues a serial BREAK. Raw and LAPM modes return ErrMode.
	SendBreak(time.Duration) error
	// ReadEvents removes up to len(dst) events, oldest first.
	ReadEvents([]Event) int
	State() State
	// Carrier reports whether training and any required link setup succeeded.
	Carrier() bool
	Stats() Stats
	// Hangup disconnects the modem but leaves buffered input readable.
	Hangup() error
	// Reset returns to idle and discards data, events and counters.
	Reset() error
	// Close permanently stops the modem. Reset then returns ErrClosed.
	Close() error
}

type modem struct {
	mu  sync.Mutex
	cfg Config
	session
}

type session struct {
	v8                                              *v8Session
	tx                                              fsk.Transmitter
	rx                                              fsk.Receiver
	psk                                             *phaseSession
	qam32                                           *v32.Pump
	retrainUntil                                    uint64
	tail                                            uint64
	link                                            *v42.Link
	txBitRate                                       int
	rxChannel                                       Channel
	input, output                                   queue
	decoder                                         serial.Decoder
	word                                            uint16
	left, breakBits                                 int
	pendingBreak                                    time.Duration
	state                                           State
	stats                                           Stats
	events                                          [128]Event
	head, count                                     int
	threshold                                       float64
	good, bad                                       uint64
	acquire, loss, timeout, delay, toneEnd, leadEnd uint64
	tone                                            dsp.Oscillator
	answer, mark                                    dsp.Correlator
	sending                                         bool
	tonePeak                                        float64
	answerSamples                                   int
	answerSeen                                      bool
}

// New returns an idle modem or ErrConfig for incompatible settings.
// Set Config.Standard to Auto for V.8, or choose a fixed profile such as V22bis.
func New(c Config) (Modem, error) {
	if err := c.defaults(); err != nil {
		return nil, err
	}
	if _, _, err := c.Channels(); err != nil {
		return nil, err
	}
	m := &modem{cfg: c}
	m.reset()
	return m, nil
}
func (m *modem) reset() {
	c := m.cfg
	p := dsp.Peak(c.Carrier.ThresholdDBm0)
	// Config is immutable. Reset the indices, keeping the two private
	// queues even when the previous call ended with unread data.
	in, out := m.input.data, m.output.data
	if in == nil {
		in, out = make([]byte, c.BufferSize), make([]byte, c.BufferSize)
	}
	m.session = session{
		decoder: serial.Decoder{Config: c.Serial},
		input:   queue{data: in}, output: queue{data: out},
		qam32:     m.qam32,
		threshold: p * p / 2, acquire: c.samples(c.Carrier.Acquire), loss: c.samples(c.Carrier.Loss),
		timeout:  c.samples(c.Training.Timeout),
		tonePeak: dsp.Peak(c.TxLevelDBm0),
	}
	m.stats.Standard = c.Standard
	if c.Standard == Auto {
		m.qam32 = nil
		m.v8 = newV8(c)
		return
	}
	if c.Role == Answer {
		m.delay = c.samples(c.Training.AnswerDelay)
		m.toneEnd = m.delay + c.samples(c.Training.AnswerTone)
	}
	m.initData(c)
}

func (m *modem) initData(c Config) {
	tx, rx, _ := c.Channels()
	m.txBitRate, m.rxChannel = tx.BitRate, rx
	m.leadEnd = m.toneEnd + c.samples(c.Training.Lead)
	profile, isV32 := v32Profiles[c.Standard]
	if !isV32 && c.Role == Originate {
		m.answer = dsp.NewCorrelator(c.SampleRate, 2100, c.SampleRate/100)
	}
	if tx.Carrier != 0 {
		if c.Link != NoLink {
			m.link = v42.New(c.Role == Originate, c.Link == V42bis)
		}
		if isV32 {
			if m.qam32 != nil {
				m.qam32.Reset()
				return
			}
			newPump := v32.New
			if profile.bis {
				newPump = v32.NewBis
			}
			m.qam32 = newPump(c.Role == Originate, tx.BitRate, m.tonePeak, m.threshold, int64(m.delay-m.stats.TxSamples), int64(m.toneEnd-m.delay))
		} else {
			m.initPhase(tx, rx)
		}
		return
	}
	m.tx = fsk.NewTransmitter(c.SampleRate, fsk.Channel{Baud: tx.Baud, Mark: tx.Mark, Space: tx.Space}, c.TxLevelDBm0)
	m.rx = fsk.NewReceiver(c.SampleRate, fsk.Channel{Baud: rx.Baud, Mark: rx.Mark, Space: rx.Space})
	m.mark = dsp.NewCorrelator(c.SampleRate, rx.Mark, c.SampleRate/100)
	m.rx.TimingGain = c.TimingGain
}
func (m *modem) Config() Config {
	c := m.cfg
	c.Standards = slices.Clone(c.Standards)
	return c
}
func (m *modem) Reset() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == Closed {
		return ErrClosed
	}
	m.reset()
	return nil
}
func (m *modem) State() State  { m.mu.Lock(); defer m.mu.Unlock(); return m.state }
func (m *modem) Carrier() bool { return m.State() == Connected }
func (m *modem) Stats() Stats {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.stats
	if m.link != nil {
		s.Link = m.link.Stats()
	}
	if m.qam32 != nil {
		s.SignalLevelDBm0 = dsp.DBm0(m.qam32.Power())
		s.Constellation, s.Equalizer, s.FrequencyOffset, s.SNR = m.qam32.Diagnostics()
		return s
	}
	if m.psk != nil {
		s.SignalLevelDBm0 = dsp.DBm0(m.psk.rx.Power)
		s.TimingError = m.psk.rx.TimingError
		if b := m.psk.bis; b != nil && b.selected && m.psk.qualified {
			s.Constellation = b.rx.Symbol
			s.Equalizer = b.rx.Equalizer.Taps
			s.FrequencyOffset = b.rx.FrequencyOffset()
			s.SNR = b.rx.SNR()
		}
		return s
	}
	s.SignalLevelDBm0 = dsp.DBm0(m.rx.Power)
	s.TimingError = m.rx.TimingError
	return s
}
func (m *modem) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state = Closed
	return nil
}
func (m *modem) Hangup() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == Closed {
		return ErrClosed
	}
	if m.state == Connected {
		m.event(CarrierLost, nil)
	}
	m.state = Disconnected
	return nil
}
func (m *modem) Start() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.start()
}
func (m *modem) start() error {
	switch m.state {
	case Closed:
		return ErrClosed
	case Disconnected:
		return ErrDisconnected
	case Idle:
		m.state = Originating
		if m.cfg.Role == Answer {
			m.state = Answering
		}
	}
	return nil
}

func (m *modem) event(t EventType, err error) *Event {
	if m.count == len(m.events) {
		m.head = (m.head + 1) % len(m.events)
		m.count--
		m.stats.DroppedEvents++
	}
	e := &m.events[(m.head+m.count)%len(m.events)]
	*e = Event{Type: t, SampleIndex: m.stats.RxSamples, Err: err}
	m.count++
	return e
}
func (m *modem) ReadEvents(dst []Event) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := min(len(dst), m.count)
	for i := range dst[:n] {
		dst[i] = m.events[m.head]
		m.head = (m.head + 1) % len(m.events)
	}
	m.count -= n
	return n
}
