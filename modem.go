package baudtone

import (
	"math"
	"sync"
	"time"

	"baudtone/dsp"
	"baudtone/modulation/fsk"
	"baudtone/modulation/v32"
	"baudtone/serial"
	"baudtone/v42"
)

type Modem interface {
	Config() Config
	Start() error
	Receive([]int16) error
	Transmit([]int16) error
	Write([]byte) (int, error)
	// TxIdle also waits for remote acknowledgment when LAPM is enabled.
	TxIdle() bool
	ReadAvailable([]byte) (int, error)
	// Raw mode represents a bit as one byte, either 0 or 1.
	WriteBits([]byte) (int, error)
	ReadBits([]byte) (int, error)
	SendBreak(time.Duration) error
	ReadEvents([]Event) int
	State() State
	Carrier() bool
	Stats() Stats
	Hangup() error
	Reset() error
	Close() error
}

type queue struct {
	data    []byte
	head, n int
}

func (q *queue) push(b byte) bool {
	if q.n == len(q.data) {
		return false
	}
	q.data[(q.head+q.n)%len(q.data)] = b
	q.n++
	return true
}
func (q *queue) pop() byte {
	v := q.data[q.head]
	q.head = (q.head + 1) % len(q.data)
	q.n--
	return v
}

type modem struct {
	mu  sync.Mutex
	cfg Config
	session
}

type session struct {
	tx                                              fsk.Transmitter
	rx                                              fsk.Receiver
	psk                                             *phaseSession
	qam32                                           *v32.Pump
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
	tx, rx, _ := c.Channels()
	p := dsp.Peak(c.Carrier.ThresholdDBm0)
	m.session = session{
		txBitRate: tx.BitRate, rxChannel: rx, decoder: serial.Decoder{Config: c.Serial},
		input: queue{data: make([]byte, c.BufferSize)}, output: queue{data: make([]byte, c.BufferSize)},
		threshold: p * p / 2, acquire: c.samples(c.Carrier.Acquire), loss: c.samples(c.Carrier.Loss),
		timeout: c.samples(c.Training.Timeout), answer: dsp.NewCorrelator(c.SampleRate, 2100, c.SampleRate/100),
		tonePeak: dsp.Peak(c.TxLevelDBm0),
	}
	if c.Role == Answer {
		m.delay = c.samples(c.Training.AnswerDelay)
		m.toneEnd = m.delay + c.samples(c.Training.AnswerTone)
	}
	m.leadEnd = m.toneEnd + c.samples(c.Training.Lead)
	if tx.Carrier != 0 {
		if c.Link != NoLink {
			m.link = v42.New(c.Role == Originate, c.Link == V42bis)
		}
		if profile, ok := v32Profiles[c.Standard]; ok {
			newPump := v32.New
			if profile.bis {
				newPump = v32.NewBis
			}
			m.qam32 = newPump(c.Role == Originate, tx.BitRate, m.tonePeak, m.threshold, int64(m.delay), int64(m.toneEnd-m.delay))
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
func (m *modem) Config() Config { return m.cfg }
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

func (m *modem) Write(data []byte) (int, error)     { return m.write(data, false) }
func (m *modem) WriteBits(data []byte) (int, error) { return m.write(data, true) }
func (m *modem) write(data []byte, raw bool) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if raw != m.cfg.RawBits {
		return 0, ErrMode
	}
	if err := m.start(); err != nil {
		return 0, err
	}
	for i, b := range data {
		if raw && b > 1 {
			return i, ErrConfig
		}
		if !m.output.push(b) {
			return i, ErrFull
		}
	}
	return len(data), nil
}
func (m *modem) ReadAvailable(dst []byte) (int, error) { return m.read(dst, false) }
func (m *modem) ReadBits(dst []byte) (int, error)      { return m.read(dst, true) }
func (m *modem) read(dst []byte, raw bool) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if raw != m.cfg.RawBits {
		return 0, ErrMode
	}
	if m.state == Closed {
		return 0, ErrClosed
	}
	n := min(len(dst), m.input.n)
	for i := range dst[:n] {
		dst[i] = m.input.pop()
	}
	if m.link != nil {
		extra := m.link.Read(dst[n:])
		n += extra
		m.stats.RxBytes += uint64(extra)
		m.drainLink()
	}
	if n == 0 && m.state == Disconnected {
		return 0, ErrDisconnected
	}
	return n, nil
}
func (m *modem) SendBreak(d time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.RawBits || m.link != nil {
		return ErrMode
	}
	if d <= 0 || d > time.Hour {
		return ErrConfig
	}
	if err := m.start(); err != nil {
		return err
	}
	// V.22bis can still fall back to 1200 bps before the next frame.
	m.pendingBreak = d
	return nil
}
func (m *modem) TxIdle() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.output.n == 0 && !m.sending && m.pendingBreak == 0 && m.breakBits == 0 &&
		m.stats.TxSamples >= m.tail && (m.link == nil || m.link.Idle())
}

func (m *modem) source(dst []byte) int {
	n := min(len(dst), m.output.n)
	for i := range dst[:n] {
		dst[i] = m.output.pop()
	}
	m.stats.TxBytes += uint64(n)
	return n
}

func (m *modem) drainLink() {
	q := &m.input
	for q.n < len(q.data) {
		i := (q.head + q.n) % len(q.data)
		n := m.link.Read(q.data[i : i+min(len(q.data)-i, len(q.data)-q.n)])
		if n == 0 {
			break
		}
		q.n += n
		m.stats.RxBytes += uint64(n)
	}
}

func (m *modem) checkLink() error {
	if m.link == nil {
		return nil
	}
	if err := m.link.Err(); err != nil {
		m.state = Disconnected
		if err == v42.ErrTimeout {
			err = ErrTimeout
		}
		if err == v42.ErrClosed {
			err = ErrDisconnected
		}
		m.event(LinkFailed, err)
		return err
	}
	if m.state != Connected && m.link.Connected() {
		m.state = Connected
		m.event(LinkEstablished, nil)
		m.event(ConnectionEstablished, nil)
	}
	return nil
}

func (m *modem) nextBit() byte {
	if m.link != nil {
		if m.stats.TxSamples < m.leadEnd || m.stats.TxBitRate == 0 {
			return 1
		}
		m.stats.TxBits++
		return m.link.NextBit(m.source)
	}
	if m.stats.TxSamples < m.leadEnd || (m.cfg.Training.WaitCarrier && m.state != Connected) {
		return 1
	}
	if m.left == 0 {
		if d := m.pendingBreak; d != 0 {
			m.breakBits = max(m.cfg.Serial.Width(), int((d*time.Duration(m.txBitRate)+time.Second-1)/time.Second))
			m.pendingBreak = 0
		}
		m.sending = m.breakBits > 0 || m.output.n > 0
		if m.breakBits > 0 {
			m.breakBits--
			if m.breakBits == 0 {
				m.word = 3
				m.left = 2
			}
			return 0
		}
		if m.output.n == 0 {
			return 1
		}
		b := m.output.pop()
		if m.cfg.RawBits {
			m.stats.TxBits++
			return b
		}
		m.word = m.cfg.Serial.Encode(b)
		m.left = m.cfg.Serial.Width()
		m.stats.TxBytes++
	}
	b := byte(m.word & 1)
	m.word >>= 1
	m.left--
	m.stats.TxBits++
	return b
}
func (m *modem) Transmit(dst []int16) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.start(); err != nil {
		clear(dst)
		return err
	}
	for i := range dst {
		switch {
		case m.qam32 != nil:
			dst[i] = m.qam32.Next(m.v32Bit)
		case m.psk != nil:
			dst[i] = m.transmitPhase()
		case m.stats.TxSamples < m.delay:
			dst[i] = 0
		case m.stats.TxSamples < m.toneEnd:
			dst[i] = dsp.Clip(m.tonePeak * m.tone.Next(2*math.Pi*2100/float64(m.cfg.SampleRate)))
		default:
			dst[i] = m.tx.Next(m.nextBit)
		}
		m.stats.TxSamples++
	}
	return m.checkLink()
}

func (m *modem) accept(b byte) {
	m.stats.RxBits++
	if m.link != nil {
		if m.link.ReceiveBit(b) {
			m.drainLink()
		}
		return
	}
	if !m.cfg.RawBits {
		v, res := m.decoder.Push(b)
		switch res {
		case serial.More:
			return
		case serial.FramingError:
			m.stats.FramingErrors++
			m.event(FramingError, nil)
			return
		case serial.ParityError:
			m.stats.ParityErrors++
			m.event(ParityError, nil)
			return
		case serial.Break:
			m.stats.Breaks++
			m.event(BreakDetected, nil)
			return
		}
		b = v
		m.stats.RxBytes++
	}
	if !m.input.push(b) {
		m.stats.Overflows++
		m.event(BufferOverflow, ErrFull)
	}
}

func (m *modem) Receive(src []int16) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.start(); err != nil {
		return err
	}
	for _, x := range src {
		m.stats.RxSamples++
		if m.qam32 != nil {
			if err := m.receiveV32(x); err != nil {
				return err
			}
			continue
		}
		if m.psk != nil {
			if err := m.receivePhase(x); err != nil {
				return err
			}
			continue
		}
		b, ready := m.rx.Push(x)
		signal := m.rx.InBand > m.threshold && m.rx.InBand > 0.42*m.rx.Power
		if m.state != Connected {
			if m.state != Training {
				m.state = Handshake
			}
			if m.cfg.Role == Originate && !m.answerSeen {
				if m.answer.Push(float64(x)) > max(m.threshold, 0.8*m.rx.Power) {
					m.answerSamples++
				} else {
					m.answerSamples = 0
				}
				if m.answerSamples > m.cfg.SampleRate/10 {
					m.answerSeen = true
					m.event(AnswerToneDetected, nil)
				}
			}
			if m.timeout != 0 && m.stats.RxSamples >= m.timeout {
				m.state = Disconnected
				m.event(TrainingFailed, ErrTimeout)
				return ErrTimeout
			}
			// A 2100 Hz answer tone is also V.23 space. Acquire on idle mark.
			// A symbol-length V.23 detector also admits many off-channel
			// tones. Confirm the preamble with a narrower 10 ms correlator.
			mark := m.mark.Push(float64(x))
			if !signal || mark < max(m.threshold, 0.55*m.rx.Power) || (ready && b == 0) {
				m.good = 0
				continue
			}
			if m.state != Training {
				m.state = Training
				m.event(TrainingStarted, nil)
			}
			m.good++
			if m.good < m.acquire {
				continue
			}
			m.state = Connected
			m.stats.TxBitRate, m.stats.RxBitRate = m.txBitRate, m.rxChannel.BitRate
			m.stats.CarrierFrequency = float64(m.rxChannel.Mark)
			m.event(CarrierDetected, nil)
			m.event(TrainingCompleted, nil)
			m.event(ConnectionEstablished, nil)
		}
		if !signal {
			m.bad++
			if m.bad >= m.loss {
				m.state = Disconnected
				m.stats.CarrierFrequency = 0
				m.event(CarrierLost, nil)
				return ErrDisconnected
			}
		} else {
			m.bad = 0
		}
		if ready && signal {
			m.accept(b)
		}
	}
	return m.checkLink()
}
