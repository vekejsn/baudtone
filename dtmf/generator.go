// Package dtmf generates and detects in-band telephone keypad tones in
// signed 16-bit mono PCM. Instances are sample driven and independent.
package dtmf

import (
	"errors"
	"math"
	"strings"
	"time"

	"baudtone/dsp"
)

const Keys = "123A456B789C*0#D"

var frequencies = [8]float64{697, 770, 852, 941, 1209, 1336, 1477, 1633}

var (
	ErrConfig = errors.New("dtmf: invalid sample rate, timing or level")
	ErrDigit  = errors.New("dtmf: invalid keypad character")
	ErrFull   = errors.New("dtmf: digit queue full")
)

type Config struct {
	SampleRate int           // 8000..192000, default 8000
	Tone, Gap  time.Duration // defaults: 100 ms on, 70 ms off
	LevelDBm0  float64       // per sinusoid, default -10
}

type Generator struct {
	step                 [8]float64
	lo, hi               dsp.Oscillator
	peak                 float64
	tone, gap, ramp, pos int
	keys                 [256]byte
	head, count          int
}

func NewGenerator(c Config) (*Generator, error) {
	if c.SampleRate == 0 {
		c.SampleRate = 8000
	}
	if c.Tone == 0 {
		c.Tone = 100 * time.Millisecond
	}
	if c.Gap == 0 {
		c.Gap = 70 * time.Millisecond
	}
	if c.LevelDBm0 == 0 {
		c.LevelDBm0 = -10
	}
	if c.SampleRate < 8000 || c.SampleRate > 192000 || c.Tone < time.Millisecond || c.Gap < time.Millisecond ||
		c.Tone > time.Minute || c.Gap > time.Minute || !(c.LevelDBm0 >= -60 && c.LevelDBm0 <= -3) {
		return nil, ErrConfig
	}
	samples := func(d time.Duration) int { return int((d*time.Duration(c.SampleRate) + time.Second/2) / time.Second) }
	g := &Generator{peak: dsp.Peak(c.LevelDBm0), tone: samples(c.Tone), gap: samples(c.Gap), ramp: samples(2 * time.Millisecond)}
	for i, f := range frequencies {
		g.step[i] = 2 * math.Pi * f / float64(c.SampleRate)
	}
	return g, nil
}

// Queue appends up to 256 outstanding keys atomically. Lowercase A-D
// are accepted. Each key includes a trailing silent interval.
func (g *Generator) Queue(keys string) error {
	if len(keys) > len(g.keys)-g.count {
		return ErrFull
	}
	for i := 0; i < len(keys); i++ {
		b := keys[i]
		if b >= 'a' && b <= 'd' {
			b -= 'a' - 'A'
		}
		k := strings.IndexByte(Keys, b)
		if k < 0 {
			return ErrDigit
		}
		g.keys[(g.head+g.count+i)%len(g.keys)] = byte(k)
	}
	g.count += len(keys)
	return nil
}

// Generate fills dst, zeroing any unused suffix. It returns the number of
// samples belonging to queued digits, including their gaps.
func (g *Generator) Generate(dst []int16) int {
	for i := range dst {
		if g.count == 0 {
			clear(dst[i:])
			return i
		}
		dst[i] = 0
		if g.pos < g.tone {
			k := g.keys[g.head]
			x := g.lo.Next(g.step[k/4]) + g.hi.Next(g.step[4+k%4])
			// A short raised cosine suppresses clicks at key boundaries.
			if edge := min(g.pos, g.tone-1-g.pos); edge < g.ramp {
				x *= 0.5 - 0.5*math.Cos(math.Pi*float64(edge)/float64(g.ramp))
			}
			dst[i] = dsp.Clip(g.peak * x)
		}
		g.pos++
		if g.pos == g.tone+g.gap {
			g.pos = 0
			g.lo, g.hi = dsp.Oscillator{}, dsp.Oscillator{}
			g.head = (g.head + 1) % len(g.keys)
			g.count--
		}
	}
	return len(dst)
}

func (g *Generator) Reset() {
	g.head, g.count, g.pos = 0, 0, 0
	g.lo, g.hi = dsp.Oscillator{}, dsp.Oscillator{}
}
