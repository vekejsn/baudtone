package baudtone

import "baudtone/serial"

func (m *modem) v32Bit() byte {
	if m.stats.TxBitRate == 0 {
		return 1
	}
	b := m.nextBit()
	if m.sending {
		// 13 symbols of pulse shaping at 2400 baud.
		m.tail = m.stats.TxSamples + 44
	}
	return b
}

func (m *modem) receiveV32(x int16) error {
	p := m.qam32
	p.Push(x, m.accept)
	if m.cfg.Training.AutoRetrain && m.state == Connected && p.Retrain() {
		m.retrainUntil = m.stats.RxSamples + 45*8000
		if m.timeout > 0 {
			m.retrainUntil = m.stats.RxSamples + m.timeout
		}
		m.stats.Retrains++
		m.stats.CarrierFrequency = 0
		m.stats.TxBitRate, m.stats.RxBitRate = 0, 0
		m.bad, m.left, m.sending = 0, 0, false
		m.decoder = serial.Decoder{Config: m.cfg.Serial}
		m.state = Handshake
	}
	if m.stats.TxBitRate == 0 {
		deadline := m.timeout
		if m.retrainUntil != 0 {
			deadline = m.retrainUntil
		}
		if deadline != 0 && m.stats.RxSamples >= deadline {
			m.state = Disconnected
			m.event(TrainingFailed, ErrTimeout)
			return ErrTimeout
		}
		if p.AnswerSeen && !m.answerSeen {
			m.answerSeen = true
			m.event(AnswerToneDetected, nil)
		}
		if !p.Training() {
			m.state = Handshake
			return nil
		}
		if m.state != Training {
			m.state = Training
			m.event(TrainingStarted, nil)
		}
		if rate := p.Rate(); rate != 0 {
			m.txBitRate = rate
			m.stats.CarrierFrequency = 1800
			m.event(CarrierDetected, nil)
			if m.retrainUntil != 0 {
				m.retrainUntil = 0
				m.state = Connected
				m.stats.TxBitRate, m.stats.RxBitRate = rate, rate
				if m.link != nil {
					m.link.Resume(rate)
				}
				m.event(RateNegotiated, nil).Value = float64(rate)
				m.event(TrainingCompleted, nil)
			} else {
				m.phaseConnected()
			}
		}
		return nil
	}
	if p.Power() < m.threshold {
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
	return nil
}
