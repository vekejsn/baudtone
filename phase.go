package baudtone

import (
	"math"
	"math/bits"
	"time"

	"baudtone/dsp"
	"baudtone/modulation/dpsk"
)

// V.22 §6.2 (1200 bps) and Bell 212A high speed share the scrambled
// mark exchange. The initial answering signal is U1 or a 2225 Hz tone.
type phaseSession struct {
	tx                             *dpsk.Transmitter
	rx                             *dpsk.Receiver
	u1, u0, bell                   dsp.Correlator
	guard                          dsp.Oscillator
	guardStep, guardPeak           float64
	power                          float64
	toneRun, txStart, txData, tail uint64
	bypass, qualified, respond     bool
	firstScrambled                 uint64
	marks                          int
	changes                        uint32
	lastWire                       byte
	bis                            *bisSession
}

func (m *modem) initPhase(tx, rx Channel) {
	c := m.cfg
	r := c.SampleRate
	p := &phaseSession{
		tx:     dpsk.NewTransmitter(r, tx.Carrier, c.TxLevelDBm0),
		rx:     dpsk.NewReceiver(r, rx.Carrier, c.TimingGain),
		bypass: c.Training.BypassHandshake || c.Training.Immediate,
	}
	m.psk = p
	if c.Standard == V22bis {
		m.initBis()
	}
	if hz := c.Training.GuardToneHz; hz != 0 && c.Role == Answer {
		p.guardStep = 2 * math.Pi * float64(hz) / float64(r)
		level := c.TxLevelDBm0 - 6
		if hz == 550 {
			level = c.TxLevelDBm0 - 3
		}
		p.guardPeak = dsp.Peak(level)
	}
	if p.bypass {
		m.delay, m.toneEnd = 0, 0
		m.leadEnd = c.samples(c.Training.Lead)
		if p.bis != nil {
			m.leadEnd += p.bis.switchTx
		}
		return
	}
	if c.Role == Originate {
		// Unscrambled 11 rotates by -90 degrees per symbol (2400-150).
		p.u1 = dsp.NewCorrelator(r, 2250, r/50)
		p.u0 = dsp.NewCorrelator(r, 2550, r/50)
		p.bell = dsp.NewCorrelator(r, 2225, r/50)
	} else if c.Standard == Bell212A {
		if m.delay == 0 {
			m.delay = c.samples(2 * time.Second)
		}
		m.toneEnd = m.delay
	} else {
		p.txStart = m.toneEnd + c.samples(75*time.Millisecond)
	}
}

func (m *modem) phaseBit() byte {
	p := m.psk
	if !p.bypass && (!p.qualified || m.stats.TxSamples < p.txData) {
		return 1
	}
	b := m.nextBit()
	if m.sending {
		// Include the complete transmit filter impulse response in Drain.
		p.tail = m.stats.TxSamples + uint64((8*m.cfg.SampleRate+dpsk.Baud-1)/dpsk.Baud)
	}
	return b
}

func (m *modem) transmitPhase() int16 {
	p := m.psk
	t := m.stats.TxSamples
	if !p.bypass {
		if m.cfg.Role == Originate {
			if !p.respond || t < p.txStart {
				return 0
			}
		} else {
			if t < m.delay {
				return 0
			}
			if m.cfg.Standard == Bell212A && !p.qualified {
				return m.phaseTone(2225)
			}
			if t < m.toneEnd {
				return m.phaseTone(2100)
			}
			if t < p.txStart {
				return 0
			}
		}
	}
	mode := dpsk.Data
	if !p.bypass && m.cfg.Role == Answer && !p.qualified {
		mode = dpsk.U1
	}
	if p.bis != nil {
		mode = p.bis.mode(t, mode)
	}
	x := p.tx.NextMode(mode, m.phaseBit)
	if p.guardStep == 0 {
		return x
	}
	return dsp.Clip(float64(x) + p.guardPeak*p.guard.Next(p.guardStep))
}

func (m *modem) phaseTone(hz float64) int16 {
	return dsp.Clip(m.tonePeak * m.tone.Next(2*math.Pi*hz/float64(m.cfg.SampleRate)))
}

func (m *modem) listenForAnswer(x float64) {
	p := m.psk
	c := m.cfg
	p.power += 100 / float64(c.SampleRate) * (x*x - p.power)
	if !m.answerSeen && m.answer.Push(x) > max(m.threshold, 0.75*p.power) {
		m.answerSamples++
		if m.answerSamples > c.SampleRate/10 {
			m.answerSeen = true
			m.event(AnswerToneDetected, nil)
		}
	} else {
		m.answerSamples = 0
	}
	energy := max(p.u1.Push(x), p.u0.Push(x), p.bell.Push(x))
	if energy < max(m.threshold, 0.55*p.power) {
		p.toneRun = 0
		return
	}
	p.toneRun++
	// Account for the initial fill time of the 20 ms tone detectors.
	if p.toneRun >= c.samples(140*time.Millisecond) {
		if !m.answerSeen {
			m.answerSeen = true
			m.event(AnswerToneDetected, nil)
		}
		p.respond = true
		p.txStart = m.stats.RxSamples + c.samples(456*time.Millisecond)
		if p.bis != nil {
			p.bis.request(max(p.txStart, m.stats.TxSamples), c)
		}
	}
}

func (m *modem) receivePhase(x int16) error {
	p := m.psk
	c := m.cfg
	now := m.stats.RxSamples
	if m.stats.TxBitRate == 0 {
		if m.timeout != 0 && now >= m.timeout {
			m.state = Disconnected
			m.event(TrainingFailed, ErrTimeout)
			return ErrTimeout
		}
		if m.state != Training {
			m.state = Handshake
		}
		if !p.bypass && c.Role == Originate && !p.respond {
			m.listenForAnswer(float64(x))
		}
	}
	d, ready := p.rx.Push(x)
	if p.rx.Power < m.threshold {
		p.marks, p.changes, p.firstScrambled = 0, 0, 0
		if p.qualified {
			m.bad++
			if m.bad >= m.loss {
				m.state = Disconnected
				m.stats.CarrierFrequency = 0
				m.event(CarrierLost, nil)
				return ErrDisconnected
			}
		}
		return nil
	}
	m.bad = 0
	if !ready {
		return nil
	}
	// The four inner 16-QAM points have only 1/5 of the average power.
	// Apply the carrier threshold to the running estimate above, not to
	// each of these decisions. Keep a lower gate for a transition to silence.
	floor := m.threshold
	if p.bis != nil && p.bis.selected && now >= p.bis.switchRx {
		floor /= 16
	}
	if p.rx.SymbolPower < floor {
		return nil
	}
	if b := p.bis; b != nil {
		if !p.qualified && !b.selected && (c.Role == Answer || p.respond && now >= p.txStart) {
			if b.endS1(p.rx.Wire) {
				m.selectQAM()
			}
		}
		if b.selected {
			m.receiveQAM()
			return nil
		}
	}
	if !p.qualified {
		if !p.bypass && c.Role == Originate && (!p.respond || now < p.txStart) {
			return nil
		}
		// U1 alone also descrambles to ones. Require changing wire dibits
		// in a rolling window: ignore transitions left by an earlier tone.
		p.changes <<= 1
		if p.rx.Wire != p.lastWire {
			p.changes |= 1
		}
		p.lastWire = p.rx.Wire
		if bits.OnesCount32(p.changes) < 5 {
			p.marks, p.firstScrambled = 0, 0
			return nil
		}
		if p.firstScrambled == 0 {
			p.firstScrambled = now
			if m.state != Training {
				m.state = Training
				m.event(TrainingStarted, nil)
			}
		}
		if d == 3 {
			p.marks++
		} else {
			p.marks = 0
		}
		qualify := m.acquire
		if !p.bypass {
			qualify = max(qualify, c.samples(245*time.Millisecond))
		}
		if now-p.firstScrambled < qualify || p.marks < 12 {
			return nil
		}
		p.qualified = true
		m.txBitRate = dpsk.BitRate
		m.stats.CarrierFrequency = float64(m.rxChannel.Carrier)
		m.event(CarrierDetected, nil)
		if !p.bypass {
			p.txData = now + c.samples(765*time.Millisecond)
			if c.Role == Answer {
				// An already submitted TX block cannot change from U1 to
				// scrambled mark until the next sample available to us.
				p.txData = max(m.stats.TxSamples, now) + c.samples(765*time.Millisecond)
			}
		}
	}
	if m.stats.TxBitRate == 0 {
		if !p.bypass && c.Role == Answer && m.stats.TxSamples < p.txData {
			return nil
		}
		m.phaseConnected()
	}
	m.accept(d >> 1)
	m.accept(d & 1)
	return nil
}

func (m *modem) phaseConnected() {
	m.state = Connected
	m.stats.TxBitRate, m.stats.RxBitRate = m.txBitRate, m.txBitRate
	if m.psk.bis != nil {
		m.event(RateNegotiated, nil).Value = float64(m.txBitRate)
	}
	m.event(TrainingCompleted, nil)
	if m.link != nil {
		m.state = Handshake
		m.link.Start(m.txBitRate)
		return
	}
	m.event(ConnectionEstablished, nil)
}
