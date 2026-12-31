package fax

import "baudtone/internal/hdlc"

// T.4 Annex A: one partial page holds up to 256 numbered FCD frames.
// Retain the encoded octets across PPRs. The receiver advances the image
// decoder only after the whole block is present and has passed FCS.
type ecmBlock struct {
	data                                          [256][260]byte
	length                                        [256]int
	missing                                       [32]byte
	wire                                          [14400 / 5]byte
	size, count, sent, index, pos, total, retries int
	block                                         byte
	last, rcp                                     bool
}

func (e *ecmBlock) reset(small bool) {
	e.size = 256
	if small {
		e.size = 64
	}
	e.advance(true)
}

func (e *ecmBlock) freshPage() bool { return e.block == 0 && e.retries == 0 }

func (e *ecmBlock) advance(last bool) {
	e.block++
	if last {
		e.block = 0
	}
	clear(e.length[:])
	e.count, e.retries = 0, 0
	e.last, e.rcp = false, false
}

func (e *ecmBlock) start(s *Session) {
	e.pos, e.total, e.index, e.sent = 0, 0, 0, 0
	if s.relay {
		return
	}
	// A 200 ms preamble lets the HDLC receiver synchronize after training.
	for range s.stats.BitRate / 40 {
		e.total = len(hdlc.Flag(e.wire[:e.total]))
	}
}

func (e *ecmBlock) fill(s *Session, i int) {
	p := e.data[i][:4+e.size]
	p[0], p[1], p[2], p[3] = 0xff, 0x03, 0x06, byte(i)
	clear(p[4:])
	for j := range e.size * 8 {
		b := s.imageBit()
		if b == endOfImage {
			e.last = true
			break
		}
		p[4+j/8] |= b << (j % 8)
	}
	e.count++
	if s.row > s.pages[s.stats.Pages].Height() && s.linePos == s.line.n {
		e.last = true
	}
}

// nextFrame returns an FCD frame without HDLC framing or FCS.
func (e *ecmBlock) nextFrame(s *Session) []byte {
	for e.index < 256 {
		i := e.index
		if e.retries == 0 {
			if e.last {
				break
			}
			e.fill(s, i)
		} else {
			if i >= e.count {
				break
			}
			if e.missing[i/8]&(1<<(i%8)) == 0 {
				e.index++
				continue
			}
			s.stats.RetransmittedFrames++
		}
		e.index++
		e.sent++
		return e.data[i][:4+e.size]
	}
	return nil
}

func (e *ecmBlock) bit(s *Session) byte {
	if e.pos == e.total {
		if frame := e.nextFrame(s); frame != nil {
			e.total = len(hdlc.Frame(e.wire[:0], frame))
			e.pos = 0
		} else {
			if e.rcp {
				s.tail++
				return 1
			}
			e.rcp = true
			wire := e.wire[:0]
			for range 3 {
				wire = hdlc.Frame(wire, rcpFrame[:])
			}
			e.pos, e.total = 0, len(hdlc.Flag(wire))
		}
	}
	e.pos++
	return e.wire[e.pos-1]
}

func (e *ecmBlock) receive(f []byte) {
	if f[0] != 0xff || f[1] != 0x03 {
		return
	}
	if f[2] == 0x86 {
		e.rcp = true
		return
	}
	if f[2] != 0x06 || len(f) < 5 || len(f) > 4+e.size {
		return
	}
	i := f[3]
	e.length[i] = copy(e.data[i][:], f[4:])
}

func (s *Session) repeatFrames(bitmap []byte) {
	e := &s.ecm
	e.retries++
	if e.retries > 3 {
		s.err = ErrPage
		return
	}
	copy(e.missing[:], bitmap)
	for i := range e.count {
		if bitmap[i/8]&(1<<(i%8)) != 0 {
			e.rcp = false
			s.stats.Retries++
			s.enter(sendPage)
			return
		}
	}
	s.err = ErrProtocol
}

func (s *Session) commitBlock(f []byte) bool {
	e := &s.ecm
	if f[4] != byte(s.stats.Pages) || f[5] != e.block {
		s.err = ErrProtocol
		return false
	}
	// A retransmitted PPS may count only frames in the latest burst.
	if e.retries == 0 {
		e.count = int(f[6]) + 1
	}
	clear(e.missing[:])
	need := false
	for i, n := range e.length {
		if n == 0 || i < e.count-1 && n != e.size {
			e.missing[i/8] |= 1 << (i % 8)
			if i < e.count {
				need = true
			}
		}
	}
	if need {
		e.retries++
		if e.retries > 3 {
			s.err = ErrPage
			return false
		}
		e.rcp = false
		s.stats.Retries++
		s.command(ppr, readPage)
		return false
	}
	for i := range e.count {
		if s.stats.Encoding == MMR {
			s.image.mmr(e.data[i][:e.length[i]])
			continue
		}
		for _, v := range e.data[i][:e.length[i]] {
			for j := range 8 {
				s.image.bit(v >> j & 1)
			}
		}
	}
	last := f[3]&0xfe != 0
	if s.image.bad || !last && e.block == 255 {
		s.err = ErrPage
		return false
	}
	e.advance(last)
	if !last {
		s.command(mcf, readPage)
	}
	return last
}
