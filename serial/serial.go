// Package serial implements asynchronous start-stop framing, LSB first.
package serial

import "math/bits"

type Parity uint8

const (
	None Parity = iota
	Even
	Odd
)

type Config struct {
	DataBits int
	Parity   Parity
	StopBits int
}

func (c Config) Valid() bool {
	return c.DataBits >= 5 && c.DataBits <= 8 && c.Parity <= Odd && (c.StopBits == 1 || c.StopBits == 2)
}

func (c Config) Width() int {
	n := 1 + c.DataBits + c.StopBits
	if c.Parity != None {
		n++
	}
	return n
}

func (c Config) parity(v byte) byte {
	p := byte(bits.OnesCount8(v) & 1)
	if c.Parity == Odd {
		p ^= 1
	}
	return p
}

// Encode packs a frame with its start bit in bit zero.
func (c Config) Encode(v byte) uint16 {
	v &= (1 << c.DataBits) - 1
	w := uint16(v) << 1
	n := 1 + c.DataBits
	if c.Parity != None {
		w |= uint16(c.parity(v)) << n
		n++
	}
	return w | (1<<c.StopBits-1)<<n
}

type Result uint8

const (
	More Result = iota
	Data
	ParityError
	FramingError
	Break
)

type Decoder struct {
	Config Config
	pos    int
	word   uint16
	broken bool
}

// Push accepts a single bit. A sustained space produces one BREAK until mark.
func (d *Decoder) Push(b byte) (byte, Result) {
	if d.broken {
		d.broken = b == 0
		return 0, More
	}
	if d.pos == 0 && b == 1 {
		return 0, More
	}
	d.word |= uint16(b) << d.pos
	d.pos++
	c := d.Config
	if d.pos < c.Width() {
		return 0, More
	}
	w := d.word
	d.pos, d.word = 0, 0
	if w == 0 {
		d.broken = true
		return 0, Break
	}
	if w>>(c.Width()-c.StopBits) != 1<<c.StopBits-1 {
		return 0, FramingError
	}
	v := byte((w >> 1) & (1<<c.DataBits - 1))
	if c.Parity != None && byte(w>>(1+c.DataBits))&1 != c.parity(v) {
		return 0, ParityError
	}
	return v, Data
}
