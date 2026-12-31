package dtmf

import "math"

// Detector evaluates overlapping 25 ms windows on a 5 ms clock. Each
// qualified press produces one digit, regardless of how long it is held.
type Detector struct {
	rate, hop, fill   int
	input             []int16
	window, work      []float64
	coeff             [8]float64
	candidate, active byte
	hits, misses      int
}

func NewDetector(rate int) (*Detector, error) {
	if rate == 0 {
		rate = 8000
	}
	if rate < 8000 || rate > 192000 {
		return nil, ErrConfig
	}
	hop := (rate + 100) / 200
	n := 5 * hop
	d := &Detector{rate: rate, hop: hop, input: make([]int16, n), window: make([]float64, n), work: make([]float64, n)}
	for i := range d.window {
		d.window[i] = 0.5 - 0.5*math.Cos(2*math.Pi*float64(i)/float64(n))
	}
	for i, f := range frequencies {
		d.coeff[i] = d.coefficient(f)
	}
	d.Reset()
	return d, nil
}

func (d *Detector) Reset() {
	d.fill, d.hits, d.misses = 2*d.hop, 0, 0
	clear(d.input[:d.fill])
	d.candidate, d.active = 0, 0
}

func (d *Detector) coefficient(hz float64) float64 {
	return 2 * math.Cos(2*math.Pi*hz/float64(d.rate))
}

func (d *Detector) power(coeff float64) float64 {
	var a, b float64
	for _, x := range d.work {
		a, b = x+coeff*a-b, a
	}
	return a*a + b*b - coeff*a*b
}

// Check dominance within a group, then interpolate the Hann-window peak
// from its adjacent bins. This distinguishes frequency error from twist.
func (d *Detector) peak(start int) (int, float64) {
	best := start
	var top, second float64
	for i := start; i < start+4; i++ {
		p := d.power(d.coeff[i])
		if p > top {
			best, top, second = i, p, top
		} else if p > second {
			second = p
		}
	}
	if top <= second*5 {
		return -1, 0
	}
	f := frequencies[best]
	bin := float64(d.rate) / float64(len(d.input))
	left := math.Sqrt(d.power(d.coefficient(f - bin)))
	right := math.Sqrt(d.power(d.coefficient(f + bin)))
	offset := 2 * bin * (right - left) / (left + 2*math.Sqrt(top) + right)
	if math.Abs(offset) > 0.024*f {
		return -1, 0
	}
	n := float64(len(d.input))
	return best, 8 * d.power(d.coefficient(f+offset)) / (n * n)
}

func (d *Detector) classify() byte {
	var energy float64
	for i, s := range d.input {
		x := float64(s)
		d.work[i] = x * d.window[i]
		energy += x * x
	}
	energy /= float64(len(d.input))
	const minimum = 42000 // approximately -38 dBm0 per tone
	if energy < 2*minimum {
		return 0
	}
	row, low := d.peak(0)
	if low < minimum {
		return 0
	}
	col, high := d.peak(4)
	if high < minimum || low > 7*high || high > 2.8*low || low+high < 0.76*energy {
		return 0
	}
	return Keys[row*4+col-4]
}

// Detect appends new ASCII digits to dst. Pass dst[:0] to reuse a buffer.
// Space for 1+len(pcm)/(rate/50) digits suffices for any block alignment.
func (d *Detector) Detect(dst []byte, pcm []int16) []byte {
	for len(pcm) > 0 {
		n := copy(d.input[d.fill:], pcm)
		d.fill += n
		pcm = pcm[n:]
		if d.fill < len(d.input) {
			break
		}
		key := d.classify()
		d.fill = copy(d.input, d.input[d.hop:])
		if key != d.candidate {
			d.candidate, d.hits = key, 0
		}
		if key != d.active {
			d.misses++
			if d.misses >= 5 {
				d.active = 0
			}
		} else {
			d.misses = 0
		}
		if key != 0 && d.hits < 6 {
			d.hits++
			if d.hits == 6 && d.active == 0 {
				d.active, d.misses = key, 0
				dst = append(dst, key)
			}
		}
	}
	return dst
}
