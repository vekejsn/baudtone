package dsp

// Echo estimates a linear echo path from the local transmitted samples.
// The zero value is ready to use. 256 taps cover 32 ms at 8 kHz.
type Echo struct {
	taps    [256]float64
	history [512]float64
	pos     int
	energy  float64
}

// Cancel takes time-aligned local and line samples. Train only when
// the far end is quiet: double talk would bias the NLMS update.
func (e *Echo) Cancel(local, line int16, train bool) int16 {
	e.pos = (e.pos + len(e.taps) - 1) % len(e.taps)
	x, old := float64(local), e.history[e.pos]
	e.energy += x*x - old*old
	e.history[e.pos], e.history[e.pos+len(e.taps)] = x, x
	if e.energy == 0 {
		return line
	}
	h := e.history[e.pos : e.pos+len(e.taps)]
	err := float64(line)
	for i, w := range e.taps[:] {
		err -= w * h[i]
	}
	if train {
		step := .65 * err / (e.energy + 1e7)
		for i, v := range h {
			e.taps[i] += step * v
		}
	}
	return Clip(err)
}
