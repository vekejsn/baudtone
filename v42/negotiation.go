package v42

import (
	"encoding/binary"

	"baudtone/v42bis"
)

// V.42 §7.2.1: DC1 with alternating parity, or "EC", with eight
// additional marks after each character. Receivers accept 8..16.
var patterns = [2][2]byte{{0x11, 0x91}, {'E', 'C'}}

type detector struct {
	word                        uint16
	distance, matched, position int
}

func (d *detector) push(b byte, pattern [2]byte) bool {
	d.word = d.word>>1 | uint16(b)<<9
	d.distance++
	if d.word&0x201 != 0x200 {
		return false
	}
	c := byte(d.word >> 1)
	if d.distance < 18 || d.distance > 26 || c != pattern[d.matched%2] {
		if c != pattern[0] {
			return false
		}
		d.matched = 0
	}
	d.distance = 0
	d.matched++
	return d.matched == 4
}

func (d *detector) bit(pattern [2]byte) byte {
	i := d.position
	d.position++
	switch n := i % 18; n {
	case 0:
		return 0
	case 1, 2, 3, 4, 5, 6, 7, 8:
		return pattern[i/18%2] >> (n - 1) & 1
	default:
		return 1
	}
}

// The data-link profile uses default N401 and k in both directions.
// P0 directions are relative to the XID initiator, not the sender.
type parameters struct {
	directions    byte
	codes, length int
}

func (p parameters) appendXID(dst []byte) []byte {
	dst = append(dst, 0x82, 0x80, 0, 20,
		3, 4, 0x8a, 0x89, 0, 0, // mandatory ISO 8885 bits; no optional HDLC modes
		5, 2, 4, 0, 6, 2, 4, 0, 7, 1, window, 8, 1, window)
	if p.directions != 0 {
		dst = append(dst, 0xf0, 0, 15, 0, 3, 'V', '4', '2',
			1, 1, p.directions, 2, 2, byte(p.codes>>8), byte(p.codes), 3, 1, byte(p.length))
	}
	return dst
}

func parseXID(src []byte) (parameters, bool) {
	p := parameters{codes: 512, length: 6}
	if len(src) == 0 || src[0] != 0x82 {
		return p, false
	}
	for src = src[1:]; len(src) > 0; {
		if src[0] == 0xff { // user data
			break
		}
		// A legacy SpanDSP XID can overstate the length of group 0x80,
		// leaving an unrecognized, truncated group. Default to LAPM in
		// that case; never search for P0 inside an unrelated group.
		if len(src) < 3 || int(binary.BigEndian.Uint16(src[1:])) > len(src)-3 {
			if src[0] != 0xf0 && src[0] != 0x80 {
				break
			}
			return p, false
		}
		group, n := src[0], int(binary.BigEndian.Uint16(src[1:]))
		field := src[3 : 3+n]
		src = src[3+n:]
		if group != 0xf0 || len(field) < 5 || field[0] != 0 || field[1] != 3 {
			continue
		}
		// V.42bis Annex A specifies ASCII V42. Some editions of
		// V.42 Table 11b instead specify 0x2a for the first octet.
		if (field[2] != 'V' && field[2] != 0x2a) || field[3] != '4' || field[4] != '2' {
			continue
		}
		for field = field[5:]; len(field) > 0; {
			if len(field) < 2 || int(field[1]) > len(field)-2 {
				return p, false
			}
			id, v := field[0], field[2:2+int(field[1])]
			field = field[2+len(v):]
			switch id {
			case 1:
				if len(v) != 1 || v[0] > 3 {
					return p, false
				}
				p.directions = v[0]
			case 2:
				if len(v) != 2 {
					return p, false
				}
				p.codes = min(int(binary.BigEndian.Uint16(v)), v42bis.MaxCodes)
			case 3:
				if len(v) != 1 || v[0] > 250 {
					return p, false
				}
				p.length = min(int(v[0]), v42bis.MaxString)
			}
		}
	}
	return p, p.codes >= 512 && p.length >= 6
}
