// Package adpcm packs fixed-width ADPCM codewords into complete packets.
package adpcm

import "errors"

var ErrPacket = errors.New("adpcm: packet must contain whole codewords and octets")

// Pack validates the packet before advancing the stateful encoder. RFC 3551
// G.726 and packed G.722 start at the low end of each octet; AAL2 starts high.
func Pack(dst []byte, count, width int, msb bool, next func(int) byte) ([]byte, error) {
	if width < 2 || width > 8 || (count%8)*width%8 != 0 {
		return dst, ErrPacket
	}
	var buf uint16
	n := 0
	for i := range count {
		word := uint16(next(i))
		if msb {
			buf = buf<<width | word
		} else {
			buf |= word << n
		}
		n += width
		if n >= 8 {
			n -= 8
			if msb {
				dst = append(dst, byte(buf>>n))
			} else {
				dst = append(dst, byte(buf))
				buf >>= 8
			}
		}
	}
	return dst, nil
}

func Unpack(src []byte, width int, msb bool, put func(byte)) error {
	if width < 2 || width > 8 || (len(src)%width)*8%width != 0 {
		return ErrPacket
	}
	mask := byte(1<<width - 1)
	var buf uint16
	n := 0
	for _, b := range src {
		if msb {
			buf = buf<<8 | uint16(b)
		} else {
			buf |= uint16(b) << n
		}
		n += 8
		for n >= width {
			n -= width
			if msb {
				put(byte(buf>>n) & mask)
			} else {
				put(byte(buf) & mask)
				buf >>= width
			}
		}
	}
	return nil
}
