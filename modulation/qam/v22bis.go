// Package qam implements the V.22bis differential-quadrant 16-QAM constellation.
package qam

import (
	"math"

	"baudtone/dsp"
)

const BitRate = 2400

// Point is the displacement relative to the 1200 bps point (3,1) of
// the same quadrant. The first of the two bits selects the Q magnitude.
func Point(pair byte) complex128 {
	return complex(float64(1+2*(pair&1)), float64(1+2*(pair>>1))) / (3 + 1i)
}

type Receiver struct {
	Equalizer              dsp.Equalizer
	phase, velocity, scale float64
	count                  int
	last                   byte
	lastError              float64
	// Symbol is the latest equalized point in constellation units.
	Symbol complex128
}

func NewReceiver() *Receiver {
	return &Receiver{Equalizer: dsp.NewEqualizer()}
}

func (r *Receiver) FrequencyOffset() float64 { return r.velocity * 600 / (2 * math.Pi) }
func (r *Receiver) SNR() float64             { return 10 * math.Log10(10/max(1e-10, r.lastError)) }

var quadrants = [4]complex128{1, 1i, -1, -1i}
var phaseBits = [4]byte{1, 0, 2, 3}

// Push consumes matched-filter samples at half-symbol spacing. During
// 1200 bps training the position within each quadrant is known (01).
// After the switch it is sliced independently of the differential dibit.
func (r *Receiver) Push(mid, z complex128, power float64, sixteen bool) byte {
	if r.count == 0 {
		r.scale = math.Sqrt(5 / max(1, power))
	}
	r.count++
	sc := complex(r.scale, 0)
	y := r.Equalizer.Filter(mid*sc, z*sc)
	if r.count <= 2 {
		return 0
	}
	if r.count == 3 {
		angle := math.Atan2(1, 3)
		if sixteen {
			angle = math.Pi / 4
		}
		r.phase = math.Atan2(imag(y), real(y)) - angle
	}
	s, c := math.Sincos(r.phase)
	v := y * complex(c, -s)
	r.Symbol = v
	var quadrant, pair byte
	if sixteen {
		if real(v) < 0 {
			quadrant = 1
		}
		if imag(v) < 0 {
			quadrant = 3 - quadrant
		}
		local := v * quadrants[(-quadrant)&3]
		if real(local) > 2 {
			pair |= 1
		}
		if imag(local) > 2 {
			pair |= 2
		}
	} else {
		// Nearest rotation of (3,1).
		u := v * (3 - 1i)
		switch {
		case real(u) > math.Abs(imag(u)):
			quadrant = 0
		case -real(u) > math.Abs(imag(u)):
			quadrant = 2
		case imag(u) > 0:
			quadrant = 1
		default:
			quadrant = 3
		}
		pair = 1
	}
	target := quadrants[quadrant] * (3 + 1i) * Point(pair)
	e := target - v
	r.lastError += 0.02 * (real(e)*real(e) + imag(e)*imag(e) - r.lastError)

	// A second-order decision-directed loop follows residual frequency
	// offset. Adapt the equalizer in the original (unrotated) domain.
	delta := v * complex(real(target), -imag(target))
	err := math.Atan2(imag(delta), real(delta))
	r.velocity = max(-0.2, min(0.2, r.velocity+0.006*err))
	r.phase = math.Remainder(r.phase+r.velocity+0.18*err, 2*math.Pi)
	mu := 0.18
	if sixteen {
		mu = 0.05
	}
	r.Equalizer.Adapt(e*complex(c, s), mu)
	d := phaseBits[(quadrant-r.last)&3]
	r.last = quadrant
	return d<<2 | pair
}
