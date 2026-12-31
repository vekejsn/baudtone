package fax

// Unlike MR, T.6 encodes every row in two dimensions, beginning with
// an imaginary white reference. There are no EOL or fill bits between rows.
var white [Stride]byte

func previous(p Page, y int) []byte {
	if y == 0 {
		return white[:]
	}
	return p.Pixels[(y-1)*Stride : y*Stride]
}

// mmr accepts a checked ECM frame. Keep an incomplete row across frame and
// partial-page boundaries. The end-of-facsimile-block code is two EOLs.
func (r *imageRx) mmr(data []byte) {
	if r.eols == 6 || r.bad {
		return
	}
	l := &r.line
	if l.n+8*len(data) > len(l.bits) {
		r.bad = true
		return
	}
	for _, v := range data {
		for i := range 8 {
			l.bits[l.n] = v >> i & 1
			l.n++
		}
	}
	bits := lineBits(l.bits[:l.n])
	for len(bits) > 0 {
		if len(bits) >= 24 {
			end := true
			for i := range 24 {
				if bits[i] != eol[i%12]-'0' {
					end = false
					break
				}
			}
			if end {
				r.eols = 6
				return
			}
		}
		tail := bits
		n := len(r.page.Pixels)
		if n+Stride > cap(r.page.Pixels) {
			if len(bits) >= 24 {
				r.bad = true
			}
			break
		}
		row := r.page.Pixels[n : n+Stride]
		if !decodeRow(row, previous(r.page, r.page.Height()), &tail) {
			break
		}
		r.page.Pixels = r.page.Pixels[:n+Stride]
		bits = tail
	}
	l.n = copy(l.bits[:], bits)
}
