// Package simulation implements deterministic, unpaced, two-way telephone lines.
package simulation

import (
	"errors"
	"math"
	"math/rand"
	"time"

	"baudtone/dsp"
)

type Outage struct{ Start, Duration time.Duration }

type Config struct {
	SampleRate                                   int
	Delay                                        time.Duration
	SNR                                          float64 // dB relative to tracked signal power; zero disables noise
	AttenuationDB, FrequencyShift, ClockDriftPPM float64
	EchoGain                                     float64
	EchoDelay                                    time.Duration
	BandLimit                                    bool // approximate 300-3400 Hz passband
	Codec                                        Codec
	PacketLoss                                   float64       // probability per 20 ms packet
	Jitter                                       time.Duration // uniform arrival variation, late packets discarded
	Interruptions                                []Outage
	Seed                                         int64
}

type Line struct {
	a, b path
}

type path struct {
	c                          Config
	rng                        *rand.Rand
	delay, echo                []float64
	tick, echoPos              int64
	offset, gain, noise, power float64
	prev, hp, lp, alpha, beta  float64
	shift                      *shifter
	transcode                  func(int16) int16
	lost                       bool
}

func NewLine(c Config) (*Line, error) {
	if c.SampleRate == 0 {
		c.SampleRate = 8000
	}
	for _, v := range []float64{c.SNR, c.AttenuationDB, c.FrequencyShift, c.ClockDriftPPM, c.EchoGain, c.PacketLoss} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, errors.New("simulation: nonfinite setting")
		}
	}
	if c.SampleRate < 8000 || c.SampleRate > 192000 || c.Delay < 0 || c.Delay > 5*time.Second ||
		c.EchoDelay < 0 || c.EchoDelay > 5*time.Second || c.Jitter < 0 || c.Jitter > time.Second ||
		c.PacketLoss < 0 || c.PacketLoss > 1 || math.Abs(c.ClockDriftPPM) > 10000 {
		return nil, errors.New("simulation: invalid line configuration")
	}
	c.Interruptions = append([]Outage(nil), c.Interruptions...)
	a, err := newPath(c, c.Seed)
	if err != nil {
		return nil, err
	}
	b, err := newPath(c, c.Seed+1)
	if err != nil {
		return nil, err
	}
	return &Line{a: a, b: b}, nil
}

func newPath(c Config, seed int64) (path, error) {
	transcode, err := c.Codec.newChannel(c.SampleRate)
	if err != nil {
		return path{}, err
	}
	r := float64(c.SampleRate)
	p := path{c: c, transcode: transcode, gain: math.Pow(10, -c.AttenuationDB/20),
		offset: c.Delay.Seconds() * r,
		alpha:  math.Exp(-2 * math.Pi * 300 / r), beta: 1 - math.Exp(-2*math.Pi*3400/r)}
	if c.SNR != 0 || c.PacketLoss != 0 || c.Jitter != 0 {
		p.rng = rand.New(rand.NewSource(seed))
	}
	if c.EchoGain != 0 {
		p.echo = make([]float64, 1+int(c.EchoDelay.Seconds()*r))
	}
	if c.ClockDriftPPM < 0 {
		p.offset += r * 0.1
	} // causal lookahead for a faster receiver
	// Only drifting clocks need an extra second of elastic storage.
	if c.ClockDriftPPM != 0 {
		p.delay = make([]float64, int(p.offset)+2+c.SampleRate)
	} else if p.offset > 0 {
		p.delay = make([]float64, int(p.offset)+2)
	}
	if c.SNR != 0 {
		p.noise = math.Pow(10, -c.SNR/20)
	}
	if c.FrequencyShift != 0 {
		p.shift = newShifter(r, c.FrequencyShift)
	}
	return p, nil
}

// Process replaces each endpoint's outgoing block with its incoming audio.
// The two buffers must be distinct. Time advances exactly len(a) samples.
func (l *Line) Process(a, b []int16) {
	if len(a) != len(b) {
		panic("simulation: unequal PCM blocks")
	}
	for i, x := range a {
		y := b[i]
		a[i] = l.a.next(float64(y), float64(x))
		b[i] = l.b.next(float64(x), float64(y))
	}
}

func (p *path) next(x, local float64) int16 {
	c := &p.c
	if p.tick%int64(c.SampleRate/50) == 0 {
		p.lost = c.PacketLoss > 0 && p.rng.Float64() < c.PacketLoss
		if c.Jitter > 0 {
			// A fixed playout deadline absorbs arrival jitter up to Delay.
			p.lost = p.lost || (2*p.rng.Float64()-1)*float64(c.Jitter) > float64(c.Delay)
		}
	}
	if p.lost {
		x = 0
	}
	if c.BandLimit {
		p.hp = p.alpha * (p.hp + x - p.prev)
		p.prev = x
		p.lp += p.beta * (p.hp - p.lp)
		x = p.lp
	}
	if p.shift != nil {
		x = p.shift.next(x)
	}
	x *= p.gain
	if p.transcode != nil {
		x = float64(p.transcode(dsp.Clip(x)))
	}
	if n := int64(len(p.delay)); n > 0 {
		p.delay[p.tick%n] = x
		d := int64(p.offset)
		i := (p.tick + n - d) % n
		x = p.delay[i] + (p.offset-float64(d))*(p.delay[(i+n-1)%n]-p.delay[i])
		if c.ClockDriftPPM != 0 {
			// Bound the elastic buffer. On long calls slip one sample at a limit.
			p.offset += c.ClockDriftPPM * 1e-6
			if p.offset < 0 {
				p.offset++
			}
			if p.offset > float64(n-2) {
				p.offset--
			}
		}
	}
	if c.EchoGain != 0 {
		p.echo[p.echoPos] = local
		p.echoPos = (p.echoPos + 1) % int64(len(p.echo))
		x += p.echo[p.echoPos] * c.EchoGain
	}
	if p.noise != 0 {
		p.power += (x*x - p.power) * (25 / float64(c.SampleRate))
		x += p.rng.NormFloat64() * p.noise * math.Sqrt(p.power)
	}
	for _, o := range c.Interruptions {
		t := float64(p.tick)/float64(c.SampleRate) - o.Start.Seconds()
		if t >= 0 && t < o.Duration.Seconds() {
			x = 0
			break
		}
	}
	p.tick++
	return dsp.Clip(x)
}

// A windowed Hilbert transformer produces the quadrature component for
// single-sideband frequency translation (distinct from sample clock drift).
type shifter struct {
	hist, taps  []float64
	pos         int
	phase, step float64
}

func newShifter(rate, hz float64) *shifter {
	n := int(rate/250)*2 + 1
	s := &shifter{hist: make([]float64, n), taps: make([]float64, n), step: 2 * math.Pi * hz / rate}
	for i := range s.taps {
		k := i - n/2
		if k%2 != 0 {
			s.taps[i] = (1 + math.Cos(math.Pi*float64(k)/float64(n/2))) / (math.Pi * float64(k))
		}
	}
	return s
}
func (s *shifter) next(x float64) float64 {
	s.hist[s.pos] = x
	n := len(s.hist)
	q := 0.0
	for i := 1; i < n; i += 2 {
		q += s.taps[i] * s.hist[(s.pos+n-i)%n]
	}
	re := s.hist[(s.pos+n-n/2)%n]
	s.pos = (s.pos + 1) % n
	sn, cs := math.Sincos(s.phase)
	s.phase += s.step
	return re*cs - q*sn
}
