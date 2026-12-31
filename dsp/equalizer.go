package dsp

// Equalizer is a complex normalized LMS filter. Supply two samples per
// symbol. The center tap introduces two symbols of decision delay.
type Equalizer struct {
	Taps    [9]complex128
	history [9]complex128
	power   float64
}

func NewEqualizer() Equalizer {
	var e Equalizer
	e.Taps[len(e.Taps)/2] = 1
	return e
}

// Filter advances by one symbol. Adapt must use the error for this output.
func (e *Equalizer) Filter(mid, symbol complex128) complex128 {
	copy(e.history[2:], e.history[:len(e.history)-2])
	e.history[0], e.history[1] = symbol, mid
	var sum complex128
	e.power = 0
	for i, x := range e.history {
		sum += e.Taps[i] * x
		e.power += real(x)*real(x) + imag(x)*imag(x)
	}
	return sum
}

// Adapt moves the taps toward the target, with error = target - output.
func (e *Equalizer) Adapt(err complex128, step float64) {
	g := err * complex(step/max(1, e.power), 0)
	for i, x := range e.history {
		e.Taps[i] += g * complex(real(x), -imag(x))
	}
}
