// Package dsp contains sample-driven signal processing primitives.
package dsp

import "math"

// Oscillator is a continuous-phase numerically controlled oscillator.
type Oscillator struct{ phase float64 }

func (o *Oscillator) Next(step float64) float64 {
	v := math.Sin(o.phase)
	o.phase += step
	if o.phase >= 2*math.Pi {
		o.phase -= 2 * math.Pi
	}
	return v
}

// Peak converts dBm0 to 16-bit peak amplitude (3.14 dBm0 full-scale sine).
func Peak(db float64) float64    { return 32767 * math.Pow(10, (db-3.14)/20) }
func DBm0(power float64) float64 { return 3.14 + 10*math.Log10(math.Max(power, 1e-12)*2/(32767*32767)) }

func Clip(x float64) int16 {
	return int16(math.Round(max(-32768, min(32767, x))))
}
