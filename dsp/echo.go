package dsp

import "math"

// Echo estimates a linear echo path from the local transmitted samples.
// The zero value is ready to use. 256 taps cover 32 ms at 8 kHz.
type Echo struct {
	taps    [256]float64
	history [512]float64
	pos     int
	energy  float64
	// Compare a second, shorter model with the full path during training.
	short                            [64]float64
	offset, trained                  int
	linePower, fullError, shortError float64
	active, compact                  bool
}

// Cancel takes time-aligned local and line samples. Train only when
// the far end is quiet: double talk would bias the NLMS update.
func (e *Echo) Cancel(local, line int16, train bool) int16 {
	e.pos = (e.pos - 1) & (len(e.taps) - 1)
	x, old := float64(local), e.history[e.pos]
	e.energy += x*x - old*old
	e.history[e.pos], e.history[e.pos+len(e.taps)] = x, x
	if !train && e.trained != 0 {
		e.finish()
	}
	if e.energy == 0 || (!train && !e.active) {
		return line
	}
	h := e.history[e.pos : e.pos+len(e.taps)]
	y := float64(line)
	if !train && e.compact {
		return Clip(y - echoDot(&e.short, h[e.offset:]))
	}
	err := y - echoDot(&e.taps, h)
	if train {
		e.adapt(h, y, err)
	}
	return Clip(err)
}

func echoDot[T [64]float64 | [256]float64](taps *T, h []float64) float64 {
	// Independent sums let the CPU overlap multiply-adds.
	var a, b, c, d float64
	_ = h[len(*taps)-1]
	for i := 0; i < len(*taps); i += 4 {
		a += (*taps)[i] * h[i]
		b += (*taps)[i+1] * h[i+1]
		c += (*taps)[i+2] * h[i+2]
		d += (*taps)[i+3] * h[i+3]
	}
	return (a + b) + (c + d)
}

func (e *Echo) adapt(h []float64, line, err float64) {
	e.trained++
	if e.trained == 1536 {
		// Center the short path on the strongest reflection, including
		// reflections close to either end of the 32 ms search window.
		peak := 0
		for i, v := range e.taps {
			if math.Abs(v) > math.Abs(e.taps[peak]) {
				peak = i
			}
		}
		e.offset = min(max(peak-len(e.short)/2, 0), len(e.taps)-len(e.short))
		copy(e.short[:], e.taps[e.offset:])
	}
	step := .65 / (e.energy + 1e7)
	if e.trained >= 1536 {
		x := h[e.offset:][:len(e.short)]
		residual := line - echoDot(&e.short, x)
		if e.trained > 3072 {
			e.linePower += line * line
			e.fullError += err * err
			e.shortError += residual * residual
		}
		for i, v := range x {
			e.short[i] += step * residual * v
		}
	}
	for i, v := range h {
		e.taps[i] += step * err * v
	}
}

func (e *Echo) finish() {
	// Compare prediction errors only after convergence. A-law silence
	// decodes to ±8. Keep the full path for short or ambiguous training.
	e.active, e.compact = true, false
	if n := e.trained - 3072; n >= 512 {
		e.active = e.linePower > 64*float64(n) && min(e.fullError, e.shortError) < e.linePower
		e.compact = e.active && e.shortError <= 1.05*e.fullError+float64(n)
	}
	e.trained = 0
	e.linePower, e.fullError, e.shortError = 0, 0, 0
}
