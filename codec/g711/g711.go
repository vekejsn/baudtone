// Package g711 implements ITU-T G.711 A-law and mu-law companding.
package g711

import "math/bits"

func EncodeA(p int16) byte {
	x, mask := int(p), byte(0xd5)
	if x < 0 {
		x = -x - 1
		mask = 0x55
	}
	seg := bits.Len(uint(x|255)) - 8
	return byte(seg<<4|(x>>max(4, seg+3))&15) ^ mask
}

func DecodeA(a byte) int16 {
	a ^= 0x55
	seg := int(a>>4) & 7
	x := int(a&15)<<4 | 8
	if seg != 0 {
		x = (x + 256) << (seg - 1)
	}
	if a&128 == 0 {
		x = -x
	}
	return int16(x)
}

func EncodeMu(p int16) byte {
	x, mask := int(p), byte(0xff)
	if x < 0 {
		x = -x
		mask = 0x7f
	}
	x = min(x, 32635) + 132
	seg := bits.Len(uint(x)) - 8
	return byte(seg<<4|(x>>(seg+3))&15) ^ mask
}

func DecodeMu(u byte) int16 {
	u = ^u
	x := ((int(u&15)<<3)+132)<<((u>>4)&7) - 132
	if u&128 != 0 {
		x = -x
	}
	return int16(x)
}
