// Package fsk implements continuous-phase binary FSK.
package fsk

import (
	"math"

	"baudtone/dsp"
)

type Channel struct{ Baud, Mark, Space int }

type Transmitter struct {
	osc               dsp.Oscillator
	step              [2]float64
	peak              float64
	phase, rate, baud int
	bit               byte
}

func NewTransmitter(rate int, c Channel, level float64) Transmitter {
	k := 2 * math.Pi / float64(rate)
	return Transmitter{rate: rate, baud: c.Baud, phase: rate, peak: dsp.Peak(level), step: [2]float64{k * float64(c.Space), k * float64(c.Mark)}}
}

func (t *Transmitter) Next(nextBit func() byte) int16 {
	if t.phase >= t.rate {
		t.phase -= t.rate
		t.bit = nextBit()
	}
	t.phase += t.baud
	return dsp.Clip(t.peak * t.osc.Next(t.step[t.bit]))
}

type Receiver struct {
	mark, space                dsp.Correlator
	step, phase, prev          float64
	locked                     bool
	age                        float64
	Power, InBand, TimingError float64
	smooth                     float64
	// TimingGain controls correction per transition, from 0 to 1.
	TimingGain float64
}

func NewReceiver(rate int, c Channel) Receiver {
	n := (rate + c.Baud/2) / c.Baud
	return Receiver{
		mark: dsp.NewCorrelator(rate, c.Mark, n), space: dsp.NewCorrelator(rate, c.Space, n),
		step: float64(c.Baud) / float64(rate), smooth: 100 / float64(rate), TimingGain: 0.18,
	}
}

// Push tracks zero crossings of the energy difference. Interpolate the edge
// within a sample; at 1200 baud on an 8 kHz line a bit is only 6 2/3 samples.
func (r *Receiver) Push(sample int16) (bit byte, ready bool) {
	x := float64(sample)
	m, s := r.mark.Push(x), r.space.Push(x)
	r.Power += r.smooth * (x*x - r.Power)
	r.InBand += r.smooth * (max(m, s) - r.InBand)
	d := m - s
	r.phase += r.step
	r.age += r.step
	if (d > 0) != (r.prev > 0) && r.prev != 0 && d != 0 {
		edge := r.step * d / (d - r.prev)
		e := edge - r.phase
		e -= math.Round(e)
		r.TimingError = e
		if !r.locked || r.age > 12 {
			r.phase = edge
			r.locked = true
		} else {
			r.phase += r.TimingGain * e
		}
		r.age = 0
	}
	// Choose the nearest sample to the center of the recovered symbol.
	if r.phase >= 0.5-r.step/2 {
		r.phase--
		ready = true
		if d > 0 {
			bit = 1
		}
	}
	r.prev = d
	return
}
