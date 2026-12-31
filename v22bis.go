package baudtone

import (
	"time"

	"baudtone/modulation/dpsk"
	"baudtone/modulation/qam"
)

// V.22bis §6.3: an S1 offer and response select 2400 bps. Until a
// response is seen the ordinary V.22 mark detector remains active.
type bisSession struct {
	rx                         *qam.Receiver
	descrambler                dpsk.Scrambler
	s1Start, s1End             uint64
	switchTx, switchRx, settle uint64
	last                       byte
	alternating, marks         int
	selected                   bool
}

func (m *modem) initBis() {
	b := &bisSession{rx: qam.NewReceiver()}
	m.psk.bis = b
	if m.psk.bypass {
		b.selected = true
		if !m.cfg.Training.Immediate {
			// A short four-point pilot gives one-way recordings a phase
			// and gain reference, without the bidirectional S1 sequence.
			b.switchTx = m.cfg.samples(350 * time.Millisecond)
			b.switchRx = m.cfg.samples(300 * time.Millisecond)
		}
	}
}

func (b *bisSession) request(start uint64, c Config) {
	b.s1Start = start
	b.s1End = start + c.samples(100*time.Millisecond)
}

func (b *bisSession) mode(t uint64, base dpsk.Mode) dpsk.Mode {
	if t >= b.s1Start && t < b.s1End {
		return dpsk.S1
	}
	if b.selected && t >= b.s1End {
		if t >= b.switchTx {
			return dpsk.QAM
		}
		return dpsk.Data
	}
	return base
}

func (b *bisSession) endS1(wire byte) bool {
	end := false
	if (wire == 0 || wire == 3) && wire^b.last == 3 {
		b.alternating++
	} else {
		end = b.alternating >= 16
		b.alternating = 0
	}
	b.last = wire
	return end
}

func (m *modem) selectQAM() {
	p, c := m.psk, m.cfg
	b := p.bis
	b.selected = true
	now := m.stats.RxSamples
	if c.Role == Answer {
		b.request(max(now, m.stats.TxSamples), c)
	}
	b.switchRx = now + c.samples(450*time.Millisecond)
	b.switchTx = now + c.samples(600*time.Millisecond)
	p.txData = b.switchTx + c.samples(200*time.Millisecond)
	if m.state != Training {
		m.state = Training
		m.event(TrainingStarted, nil)
	}
}

func (m *modem) receiveQAM() {
	p := m.psk
	b := p.bis
	now := m.stats.RxSamples
	if p.bypass && m.state == Handshake {
		m.state = Training
		m.event(TrainingStarted, nil)
		// Let the matched filter fill and the level estimate settle before
		// using it to normalize the equalizer input.
		b.settle = now + m.cfg.samples(45*time.Millisecond)
		b.switchRx += now
	}
	if now < b.settle {
		return
	}
	mid, z := p.rx.Samples()
	sixteen := now >= b.switchRx
	wire := b.rx.Push(mid, z, p.rx.Power, sixteen)
	if !sixteen {
		return
	}
	var data byte
	for i := 3; i >= 0; i-- {
		bit := b.descrambler.Decode(wire >> i & 1)
		data = data<<1 | bit
		if !p.qualified {
			if bit == 1 {
				b.marks++
			} else {
				b.marks = 0
			}
		}
	}
	if !p.qualified {
		if b.marks < 32 || now-b.switchRx < m.acquire {
			return
		}
		p.qualified = true
		m.stats.CarrierFrequency = float64(m.rxChannel.Carrier)
		m.event(CarrierDetected, nil)
		m.phaseConnected()
	}
	for i := 3; i >= 0; i-- {
		m.accept(data >> i & 1)
	}
}
