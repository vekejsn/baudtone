// Package v32 implements full-duplex V.32 and V.32bis at 2400 baud on 8 kHz PCM.
package v32

import "baudtone/internal/burst"

// Bits are packed in transmission order, first bit in the LSB.
const (
	rateSync = 0x8880
	rate4800 = 1 << 5
	rate9600 = 1 << 6
	coded    = 1 << 8
	bis      = 1<<4 | coded
	reserved = 1<<13 | 1<<14
	end      = 0xf
)

// Table 5/V.32bis assigns rate bits out of order. Index by payload
// bits per symbol so that a descending search picks the fastest offer.
var rateBits = [...]uint16{2: rate4800, 3: 1 << 9, 4: rate9600, 5: 1 << 10, 6: 1 << 12}

func negotiate(local, remote uint16) (offer, selected uint16, width int) {
	common := local & remote
	if common&bis == bis {
		for i := 6; i >= 2; i-- {
			if common&rateBits[i] != 0 {
				return common, bis | rateBits[i], i
			}
		}
	} else {
		// If either end lacks B4 or B8, use V.32 signalling. The
		// 9600 bit/s mode requires trellis support on both sides.
		if common&(rate9600|coded) == rate9600|coded {
			return common & (rate4800 | rate9600 | coded), rate9600 | coded, 4
		}
		if common&rate4800 != 0 {
			return rate4800, rate4800, 2
		}
	}
	return 0, 0, 0
}

// Tables 1 and 5/V.32: differential turns and absolute TRN phases.
var turns = [4]int{1, 2, 0, 3}
var dibits = [4]int{2, 0, 1, 3}
var absolute = [4]int{0, 3, 1, 2}
var gray = [4]int{0, 2, 3, 1}
var phases = [4]complex128{-6 - 2i, 2 - 6i, 6 + 2i, -2 + 6i}

type coder struct {
	reg     uint32
	tap     uint
	phase   int
	trellis burst.Trellis
}

func newCoder(caller bool) coder {
	if caller {
		return coder{tap: 17}
	}
	return coder{tap: 4}
}

func (c *coder) clock(q, width int, receive bool) int {
	out := 0
	for i := range width {
		b := uint32(q>>i) & 1
		v := b ^ (c.reg>>c.tap^c.reg>>22)&1
		out |= int(v) << i
		if !receive {
			b = v
		}
		c.reg = c.reg<<1 | b
	}
	return out
}

func (c *coder) training(i int) complex128 {
	q := c.clock(3, 2, false)
	c.phase = absolute[q]
	if i < 256 {
		c.phase = 2 * (q & 1)
	}
	return phases[c.phase]
}

func (c *coder) encode(q, width int) complex128 {
	q = c.clock(q, width, false)
	if width > 2 {
		return c.trellis.Encode(q, width)
	}
	c.phase = (c.phase + turns[q]) & 3
	return phases[c.phase]
}

func (c *coder) decide(z complex128) (complex128, int) {
	best := 0
	for i, v := range phases {
		if burst.Power(z-v) < burst.Power(z-phases[best]) {
			best = i
		}
	}
	q := dibits[(best-c.phase)&3]
	c.phase = best
	return phases[best], c.clock(q, 2, true)
}
