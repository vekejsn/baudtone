package baudtone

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
	if m.stats.TxBitRate == 0 {
		if m.timeout != 0 && m.stats.RxSamples >= m.timeout {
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
			m.phaseConnected()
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
