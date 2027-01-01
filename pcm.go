package baudtone

import (
	"math"

	"baudtone/dsp"
)

func (m *modem) Transmit(dst []int16) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.start(); err != nil {
		clear(dst)
		return err
	}
	for i := range dst {
		switch {
		case m.v8 != nil:
			dst[i] = m.v8.next(m.stats.TxSamples)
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

func (m *modem) Receive(src []int16) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.start(); err != nil {
		return err
	}
	for _, x := range src {
		m.stats.RxSamples++
		if m.v8 != nil {
			if err := m.receiveV8(x); err != nil {
				m.state = Disconnected
				m.event(TrainingFailed, err)
				return err
			}
			continue
		}
		if m.qam32 != nil {
			// A V.8 decision can fall inside an already transmitted block.
			// Align the first V.32 input with its first echo reference.
			if m.cfg.Standard == Auto && m.stats.RxSamples <= m.delay {
				continue
			}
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
