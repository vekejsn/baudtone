// Package hdlc provides bit-synchronous framing shared by LAPM and T.30.
package hdlc

// The largest T.4 ECM frame includes four header octets and a 16-bit FCS.
const maxFrame = 4 + 256 + 2

func fcs(p []byte) uint16 {
	sum := uint16(0xffff)
	for _, b := range p {
		sum ^= uint16(b)
		for range 8 {
			if sum&1 != 0 {
				sum = sum>>1 ^ 0x8408
			} else {
				sum >>= 1
			}
		}
	}
	return ^sum
}

func Flag(dst []byte) []byte {
	for i := range 8 {
		dst = append(dst, 0x7e>>i&1)
	}
	return dst
}

// Frame appends an opening flag, stuffed data and FCS, and a closing flag.
func Frame(dst, p []byte) []byte {
	dst = Flag(dst)
	sum := fcs(p)
	ones := 0
	for i := 0; i < len(p)+2; i++ {
		b := byte(sum)
		if i < len(p) {
			b = p[i]
		} else {
			sum >>= 8
		}
		for range 8 {
			dst = append(dst, b&1)
			if b&1 == 0 {
				ones = 0
			} else {
				ones++
				if ones == 5 {
					dst = append(dst, 0)
					ones = 0
				}
			}
			b >>= 1
		}
	}
	return Flag(dst)
}

type Receiver struct {
	buf              [maxFrame]byte
	window           byte
	pending, ones, n int
	Synced           bool
}

// Delay the de-stuffer by seven bits so it never sees the leading zero
// of a flag. Flags also resynchronize after insertions and deletions.
func (r *Receiver) Push(b byte) (frame []byte, bad bool) {
	r.window = r.window>>1 | b<<7
	r.pending++
	if r.pending < 8 {
		return nil, false
	}
	if r.window == 0x7e {
		if r.Synced && r.n != 0 {
			if r.n >= 32 && r.n%8 == 0 && fcs(r.buf[:r.n/8]) == 0x0f47 {
				frame = r.buf[:r.n/8-2]
			} else {
				bad = true
			}
		}
		r.Synced = true
		r.pending, r.ones, r.n = 0, 0, 0
		return
	}
	r.pending--
	if !r.Synced {
		return nil, false
	}
	b = r.window & 1
	if r.ones == 5 {
		r.ones = 0
		if b != 0 {
			r.Synced = false
			return nil, true
		}
		return nil, false
	}
	if r.n >= len(r.buf)*8 {
		r.Synced = false
		return nil, true
	}
	if b == 1 {
		r.ones++
	} else {
		r.ones = 0
	}
	if r.n%8 == 0 {
		r.buf[r.n/8] = 0
	}
	r.buf[r.n/8] |= b << (r.n % 8)
	r.n++
	return nil, false
}
