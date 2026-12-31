package fax

import (
	"errors"
	"strings"
)

const (
	Width    = 1728
	Stride   = Width / 8
	maxRows  = 5000
	maxPages = 64
)

var ErrDocument = errors.New("fax: unsupported or invalid document")

// Encoding is the negotiated lossless coding for the current page.
type Encoding uint8

const (
	MH  Encoding = iota // T.4 Modified Huffman
	MR                  // T.4 Modified READ
	MMR                 // T.6 Modified Modified READ (ECM only)
)

// Page contains a 1728-pixel-wide monochrome raster. Each row has Stride
// bytes, most significant pixel first, with one for black. Fine selects
// 7.7 lines/mm instead of 3.85 lines/mm.
type Page struct {
	Pixels []byte
	Fine   bool
}

func (p Page) Height() int { return len(p.Pixels) / Stride }

func (p Page) valid() bool {
	return len(p.Pixels)%Stride == 0 && p.Height() > 0 && p.Height() <= maxRows
}

// ITU-T T.4 tables 2 and 3. For each colour the first 64 entries
// terminate runs, followed by make-up codes for 64,128,...,1728.
var mh = [2][]string{
	strings.Fields(`
00110101 000111 0111 1000 1011 1100 1110 1111
10011 10100 00111 01000 001000 000011 110100 110101
101010 101011 0100111 0001100 0001000 0010111 0000011 0000100
0101000 0101011 0010011 0100100 0011000 00000010 00000011 00011010
00011011 00010010 00010011 00010100 00010101 00010110 00010111 00101000
00101001 00101010 00101011 00101100 00101101 00000100 00000101 00001010
00001011 01010010 01010011 01010100 01010101 00100100 00100101 01011000
01011001 01011010 01011011 01001010 01001011 00110010 00110011 00110100
11011 10010 010111 0110111 00110110 00110111 01100100 01100101
01101000 01100111 011001100 011001101 011010010 011010011 011010100 011010101
011010110 011010111 011011000 011011001 011011010 011011011 010011000 010011001
010011010 011000 010011011`),
	strings.Fields(`
0000110111 010 11 10 011 0011 0010 00011
000101 000100 0000100 0000101 0000111 00000100 00000111 000011000
0000010111 0000011000 0000001000 00001100111 00001101000 00001101100 00000110111 00000101000
00000010111 00000011000 000011001010 000011001011 000011001100 000011001101 000001101000 000001101001
000001101010 000001101011 000011010010 000011010011 000011010100 000011010101 000011010110 000011010111
000001101100 000001101101 000011011010 000011011011 000001010100 000001010101 000001010110 000001010111
000001100100 000001100101 000001010010 000001010011 000000100100 000000110111 000000111000 000000100111
000000101000 000001011000 000001011001 000000101011 000000101100 000001011010 000001100110 000001100111
0000001111 000011001000 000011001001 000001011011 000000110011 000000110100 000000110101 0000001101100
0000001101101 0000001001010 0000001001011 0000001001100 0000001001101 0000001110010 0000001110011 0000001110100
0000001110101 0000001110110 0000001110111 0000001010010 0000001010011 0000001010100 0000001010101 0000001011010
0000001011011 0000001100100 0000001100101`),
}

// The leading sentinel retains the length of codes beginning with zero.
var runLength [2][1 << 14]int16

func init() {
	for colour, codes := range mh {
		for i, code := range codes {
			k := 1
			for j := range code {
				k = k*2 + int(code[j]-'0')
			}
			n := i
			if i >= 64 {
				n = (i - 63) * 64
			}
			runLength[colour][k] = int16(n + 1)
		}
	}
}

type scanLine struct {
	bits [Width * 8]byte
	n    int
}

func (l *scanLine) code(s string) {
	for i := range s {
		l.bits[l.n] = s[i] - '0'
		l.n++
	}
}

const eol = "000000000001"

func endRun(row []byte, x, colour int) int {
	for x < Width && int(row[x/8]>>(7-x%8)&1) == colour {
		x++
	}
	return x
}

func (l *scanLine) run(colour, n int) {
	if n >= 64 {
		l.code(mh[colour][63+n/64])
	}
	l.code(mh[colour][n%64])
}

// In two-dimensional Modified READ coding, b1 is the first reference
// transition strictly right of a0 to the opposite colour. Initially a0
// is an imaginary white pixel to the left of the entire line.
func reference(ref []byte, x, colour int, first bool) (int, int) {
	if !first {
		x = endRun(ref, x, colour^1)
	}
	b1 := endRun(ref, x, colour)
	return b1, endRun(ref, b1, colour^1)
}

var vertical = [...]string{"0000010", "000010", "010", "1", "011", "000011", "0000011"}

func (l *scanLine) encode(row, ref []byte, coding Encoding, minBits int) {
	l.n = 0
	if coding != MMR {
		l.code(eol)
	}
	if coding == MR {
		if ref == nil {
			l.code("1")
		} else {
			l.code("0")
		}
	}
	first := true
	for x, colour := 0, 0; x < Width; {
		a1 := endRun(row, x, colour)
		if ref == nil {
			l.run(colour, a1-x)
			x, colour = a1, colour^1
			continue
		}
		b1, b2 := reference(ref, x, colour, first)
		first = false
		switch d := a1 - b1; {
		case b2 < a1:
			l.code("0001")
			x = b2
		case d >= -3 && d <= 3:
			l.code(vertical[d+3])
			x, colour = a1, colour^1
		default:
			a2 := endRun(row, a1, colour^1)
			l.code("001")
			l.run(colour, a1-x)
			l.run(colour^1, a2-a1)
			x = a2
		}
	}
	if minBits > l.n {
		clear(l.bits[l.n:minBits])
		l.n = minBits
	}
}

type lineBits []byte

func (bits *lineBits) run(colour int) int {
	total, k := 0, 1
	for len(*bits) > 0 {
		b := (*bits)[0]
		*bits = (*bits)[1:]
		k = k*2 + int(b)
		if k >= len(runLength[0]) {
			return -1
		}
		n := int(runLength[colour][k]) - 1
		if n < 0 {
			continue
		}
		total += n
		k = 1
		if n < 64 {
			return total
		}
	}
	return -1
}

func (bits *lineBits) mode() int {
	k := 1
	for len(*bits) > 0 && k < 128 {
		k = k*2 + int((*bits)[0])
		*bits = (*bits)[1:]
		switch k {
		case 3:
			return 0
		case 10, 11:
			return 2*k - 21
		case 9, 17:
			return k // horizontal, pass
		case 66, 67:
			return 4*k - 266
		case 130, 131:
			return 6*k - 783
		}
	}
	return -10000
}

func decodeLine(row, ref []byte, bits lineBits) bool {
	if !decodeRow(row, ref, &bits) {
		return false
	}
	for _, b := range bits {
		if b != 0 {
			return false
		}
	}
	return true
}

func decodeRow(row, ref []byte, bits *lineBits) bool {
	clear(row)
	first := true
	x, colour := 0, 0
	paint := func(end int) bool {
		if end < x || end > Width {
			return false
		}
		if colour == 1 {
			for i := x; i < end; i++ {
				row[i/8] |= 128 >> (i % 8)
			}
		}
		x, colour = end, colour^1
		return true
	}
	for x < Width {
		if ref == nil {
			if !paint(x + bits.run(colour)) {
				return false
			}
			continue
		}
		b1, b2 := reference(ref, x, colour, first)
		first = false
		switch mode := bits.mode(); mode {
		case 9:
			if !paint(x+bits.run(colour)) || !paint(x+bits.run(colour)) {
				return false
			}
		case 17:
			if !paint(b2) {
				return false
			}
			colour ^= 1
		default:
			if !paint(b1 + mode) {
				return false
			}
		}
	}
	return true
}

type imageRx struct {
	line        scanLine
	page        Page
	zeros, eols int
	bad, mr     bool
}

func (r *imageRx) bit(b byte) {
	if r.eols >= 6 || r.bad {
		return
	}
	l := &r.line
	if b == 1 && r.zeros >= 11 {
		tag := 0
		if r.mr {
			tag = 1
		}
		if r.eols > 0 && l.n > 11+tag {
			i := len(r.page.Pixels)
			if i+Stride > cap(r.page.Pixels) {
				r.bad = true
				return
			}
			r.page.Pixels = r.page.Pixels[:i+Stride]
			var ref []byte
			if r.mr && l.bits[0] == 0 {
				if i == 0 {
					r.bad = true
					return
				}
				ref = r.page.Pixels[i-Stride : i]
			}
			if !decodeLine(r.page.Pixels[i:], ref, l.bits[tag:l.n-11]) {
				r.bad = true
				return
			}
			r.eols = 0
		}
		r.eols++
		l.n, r.zeros = 0, 0
		return
	}
	if b == 0 {
		r.zeros++
	} else {
		r.zeros = 0
	}
	if r.eols > 0 {
		if l.n == len(l.bits) {
			r.bad = true
			return
		}
		l.bits[l.n] = b
		l.n++
	}
}
