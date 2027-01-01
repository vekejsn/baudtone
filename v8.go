package baudtone

import (
	"math"

	"baudtone/dsp"
	"baudtone/modulation/fsk"
)

// V.8 data calls use the two V.21 channels before either data pump runs.
// Timers are in 8 kHz samples. RX drives decisions; TX finishes its own
// frames even when the audio provider clocks the two directions separately.
type v8Stage byte

const (
	awaitANSam v8Stage = iota
	awaitCM
	awaitJM
	awaitCJ
	finishCM
	sendCJ
	guard
)

type v8Session struct {
	stage           v8Stage
	modes           v8Modes
	selected        Standard
	deadline, start uint64
	peak            float64
	tx              fsk.Transmitter
	rx              fsk.Receiver
	reader          menuReader
	message         []byte
	pos             int
	ansam           ansamDetector
	legacy          []legacyTone
	power           float64
}

func newV8(c Config) *v8Session {
	tx, rx, _ := c.Channels()
	v := &v8Session{
		peak:     dsp.Peak(c.TxLevelDBm0),
		tx:       fsk.NewTransmitter(8000, fsk.Channel{Baud: 300, Mark: tx.Mark, Space: tx.Space}, c.TxLevelDBm0),
		rx:       fsk.NewReceiver(8000, fsk.Channel{Baud: 300, Mark: rx.Mark, Space: rx.Space}),
		deadline: 8 * 8000,
	}
	for _, s := range c.Standards {
		v.modes |= family(s)
	}
	if c.Role == Answer {
		v.stage = awaitCM
		v.start = c.samples(c.Training.AnswerDelay)
		if v.start == 0 {
			v.start = 1600 // 200 ms initial silence
		}
		v.deadline = v.start + 5*8000
		v.addTone(mode32, 1800) // AA
		v.addTone(mode21, 980)
		v.addTone(mode23, 390)
	} else {
		v.ansam.carrier = dsp.NewCorrelator(8000, 2100, 80)
		v.addTone(mode32, 600)  // AC
		v.addTone(mode22, 2250) // U1
		v.addTone(mode21, 1650)
		v.addTone(mode23, 1300)
	}
	return v
}

func (v *v8Session) next(t uint64) int16 {
	if t < v.start {
		return 0
	}
	switch v.stage {
	case awaitCM:
		n := t - v.start
		if n >= 3300*8 {
			return 0
		}
		// ANSam with 20% AM and phase reversals every 450 ms.
		phase := 2 * math.Pi * float64(n) / 8000
		y := v.peak * math.Sin(2100*phase) * (1 + .2*math.Sin(15*phase))
		if n/3600%2 != 0 {
			y = -y
		}
		return dsp.Clip(y)
	case awaitJM, awaitCJ, finishCM, sendCJ:
		y := v.tx.Next(v.nextBit)
		if v.stage == guard {
			v.start = t + 600 // 75 ms silence after CJ
			return 0
		}
		return y
	}
	return 0
}

func (v *v8Session) nextBit() byte {
	if v.stage == finishCM && v.pos == 0 {
		v.stage = sendCJ
	}
	if v.stage == sendCJ {
		// CJ is three consecutive 8N1 zero octets without a preamble.
		if v.pos == 30 {
			v.stage = guard
			return 1
		}
		v.pos++
		if v.pos%10 == 0 {
			return 1
		}
		return 0
	}
	frame, bit := v.pos/10, v.pos%10
	word := uint16(0x3ff)
	if frame != 0 {
		word = Serial8N1().Encode(v.message[frame-1])
	}
	v.pos++
	if v.pos == 10*(len(v.message)+1) {
		v.pos = 0
	}
	return byte(word >> bit & 1)
}

func (m *modem) receiveV8(x int16) error {
	v := m.v8
	now, tx := m.stats.RxSamples, m.stats.TxSamples
	m.state = Handshake
	if now >= v.deadline || m.timeout != 0 && now >= m.timeout {
		return ErrTimeout
	}
	switch v.stage {
	case guard:
		if tx >= v.start {
			m.selectData(v.selected, true)
		}
		return nil
	case finishCM, sendCJ:
		return nil
	case awaitANSam:
		if v.ansam.push(x, m.threshold) {
			m.answerSeen = true
			m.event(AnswerToneDetected, nil)
			v.stage, v.start = awaitJM, tx+4000 // Te: 500 ms
			v.deadline = now + 6*8000
			v.message = menu(v.modes, m.cfg.Link != NoLink, 3)
		} else if f := v.detectLegacy(x, m.threshold); f != 0 {
			m.selectData(m.cfg.profile(f), false)
		}
		return nil
	case awaitCM:
		if !v.reader.synced {
			if f := v.detectLegacy(x, m.threshold); f != 0 {
				m.selectData(m.cfg.profile(f), false)
				return nil
			}
			// A conventional V.22 caller waits silently for U1.
			if tx >= v.start+3300*8 && v.modes&mode22 != 0 {
				m.selectData(m.cfg.profile(mode22), false)
				return nil
			}
		}
	}
	bit, ready := v.rx.Push(x)
	if !ready || v.rx.InBand < m.threshold {
		return nil
	}
	msg := v.reader.push(bit)
	if v.stage == awaitCJ {
		const cj = 0x200<<20 | 0x200<<10 | 0x200
		if v.reader.bits == cj {
			v.stage, v.start = guard, tx+600
		}
		return nil
	}
	if msg == nil {
		return nil
	}
	remote, link, octets := parseMenu(msg)
	common := remote & v.modes
	v.selected = m.cfg.profile(common)
	if v.selected == 0 || m.cfg.Link != NoLink && !link {
		return ErrMode
	}
	if v.stage == awaitCM {
		v.message = menu(common, m.cfg.Link != NoLink, octets)
		v.stage, v.start = awaitCJ, tx+600
		v.deadline = now + 5*8000
	} else {
		v.stage = finishCM
		v.deadline = now + 2*8000
	}
	return nil
}

// Keep queued bytes, event history and the original setup deadline. The
// training clock starts here; the answer tone has already been sent.
func (m *modem) selectData(s Standard, negotiated bool) {
	m.v8 = nil
	m.stats.Standard, m.stats.V8 = s, negotiated
	m.event(StandardSelected, nil).Value = float64(s)
	c := m.cfg
	c.Standard = s
	m.delay, m.toneEnd = m.stats.TxSamples, m.stats.TxSamples
	m.initData(c)
}

// Integrate three cycles of the 15 Hz envelope on the 2100 Hz carrier.
// A plain answer tone (even with phase reversals) must not trigger CM.
type ansamDetector struct {
	carrier               dsp.Correlator
	n                     int
	power, energy, re, im float64
}

func (a *ansamDetector) push(x int16, threshold float64) bool {
	y := float64(x)
	e := a.carrier.Push(y)
	// A partial window at the start or end of plain ANS also has
	// energy at 15 Hz. Require continuous carrier across the window.
	if e < threshold/2 {
		a.n, a.power, a.energy, a.re, a.im = 0, 0, 0, 0, 0
		return false
	}
	a.power += y * y
	a.energy += e
	s, c := math.Sincos(2 * math.Pi * 15 * float64(a.n) / 8000)
	a.re += e * c
	a.im += e * s
	a.n++
	if a.n < 1600 {
		return false
	}
	depth := math.Hypot(a.re, a.im) / a.energy
	ok := a.energy > max(threshold*1600, .7*a.power) && depth > .11 && depth < .3
	a.n, a.power, a.energy, a.re, a.im = 0, 0, 0, 0, 0
	return ok
}

type legacyTone struct {
	mode v8Modes
	tone dsp.Correlator
	run  int
}

func (v *v8Session) addTone(mode v8Modes, hz int) {
	if v.modes&mode != 0 {
		v.legacy = append(v.legacy, legacyTone{mode: mode, tone: dsp.NewCorrelator(8000, hz, 160)})
	}
}

func (v *v8Session) detectLegacy(x int16, threshold float64) v8Modes {
	y := float64(x)
	v.power += (y*y - v.power) / 80
	for i := range v.legacy {
		t := &v.legacy[i]
		if t.tone.Push(y) > max(threshold, .35*v.power) {
			t.run++
			if t.run >= 1200 {
				return t.mode
			}
		} else {
			t.run = 0
		}
	}
	return 0
}
