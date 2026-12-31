package fax

import (
	"baudtone/internal/hdlc"
	"baudtone/modulation/fsk"
)

// T.30 final frame control fields, in HDLC transmission order. Bit 0
// indicates whether the sender of the frame has received DIS.
const (
	dis = 0x80
	dcs = 0x82
	cfr = 0x84
	ftt = 0x44
	mps = 0x4e
	eop = 0x2e
	eom = 0x8e
	mcf = 0x8c
	rtn = 0x4c
	dcn = 0xfa
	crp = 0x1a
	pps = 0xbe
	ppr = 0xbc
	rnr = 0xec
	rr  = 0x6e
)

// command queues one final frame and selects the phase that follows it.
func (s *Session) command(code byte, next phase) {
	s.enter(control)
	s.after = next
	s.delay = sampleRate / 5
	frame := [35]byte{0xff, 0x13, code}
	if s.sender {
		frame[2] |= 1
	}
	n := 3
	switch code {
	case dis:
		n = s.config.writeDIS(frame[:])
	case dcs:
		n = s.writeDCS(frame[:])
	case pps:
		if s.end != 0 {
			frame[3] = s.end | 1
		}
		frame[4], frame[5], frame[6] = byte(s.stats.Pages), s.ecm.block, byte(s.ecm.sent-1)
		n = 7
	case ppr:
		n += copy(frame[3:], s.ecm.missing[:])
	}
	if s.relay {
		s.message, s.messageLen = frame, n
		return
	}

	// V.21 sends one second of flags, the HDLC frame and trailing flags.
	s.tx = fsk.NewTransmitter(sampleRate, controlChannel, -13)
	b := s.bits[:0]
	for range 37 {
		b = hdlc.Flag(b)
	}
	b = hdlc.Frame(b, frame[:n])
	b = hdlc.Flag(hdlc.Flag(b))
	s.pos, s.total = 0, len(b)
}

func (s *Session) controlBit() byte {
	if s.pos == s.total {
		return 1
	}
	s.pos++
	return s.bits[s.pos-1]
}

func (s *Session) receiveControl(x int16) {
	if b, ready := s.rx.Push(x); ready {
		if f, _ := s.frame.Push(b); f != nil {
			s.handle(f)
		}
	}
}

// handle processes a complete T.30 control frame from either V.21 or T.38.
func (s *Session) handle(f []byte) {
	if len(f) < 3 || f[0] != 0xff || f[1] != 0x13 {
		return
	}
	code := f[2] & 0xfe
	if code == dcn {
		if s.state == waitDCN {
			s.enter(done)
		} else {
			s.err = ErrProtocol
		}
		return
	}
	switch s.state {
	case waitDIS:
		if code == dis && len(f) >= 6 {
			s.acceptDIS(f)
		}
	case readPage, waitDCS:
		if code == dcs && len(f) >= 6 {
			s.acceptDCS(f)
		} else {
			s.handleRepeat(code, f)
		}
	case waitCFR:
		switch code {
		case cfr:
			s.enter(sendPage)
		case ftt:
			s.retry(ErrTraining)
		case crp, dis:
			s.retry(ErrProtocol)
		}
	case waitEnd:
		s.handlePageEnd(code, f)
	case waitMCF:
		s.handleConfirmation(code, f)
	case waitDCN:
		s.handleRepeat(code, f)
	}
}

// A lost response can cause a repeat of the previous command. Reissue
// the response without appending the same page or advancing the block.
func (s *Session) handleRepeat(code byte, f []byte) {
	if s.stats.ECM {
		if code != pps || len(f) != 7 {
			return
		}
		code = f[3] & 0xfe
		if s.state == readPage && f[4] == byte(s.stats.Pages) {
			switch {
			case s.ecm.retries > 0 && f[5] == s.ecm.block:
				s.command(ppr, readPage)
			case s.ecm.block > 0 && f[5] == s.ecm.block-1:
				s.command(mcf, readPage)
			}
			return
		}
		if s.state != waitDCN && f[4] != byte(s.stats.Pages-1) {
			return
		}
	}
	switch {
	case s.state == readPage && code == mps && s.stats.Pages > 0:
		s.command(mcf, readPage)
	case s.state == waitDCS && s.end == eom && code == eom:
		s.command(mcf, renegotiate)
	case s.state == waitDCN && code == eop:
		s.command(mcf, waitDCN)
	}
}

func (s *Session) handlePageEnd(code byte, f []byte) {
	if s.stats.ECM {
		if code != pps || len(f) != 7 || !s.commitBlock(f) {
			return
		}
		code = f[3] & 0xfe
	}
	if code != mps && code != eop && code != eom {
		return
	}
	if s.image.bad || s.image.eols < 6 || !s.image.page.valid() {
		s.command(rtn, waitDCS)
		return
	}
	if len(s.pages) == maxPages {
		s.err = ErrDocument
		return
	}
	s.pages = append(s.pages, s.image.page)
	s.stats.Pages++
	switch code {
	case eop:
		s.command(mcf, waitDCN)
	case mps:
		s.command(mcf, readPage)
	case eom:
		s.end = eom
		s.command(mcf, renegotiate)
	}
}

func (s *Session) handleConfirmation(code byte, f []byte) {
	switch code {
	case ppr:
		if s.stats.ECM && len(f) == 35 {
			s.repeatFrames(f[3:])
		}
	case rnr:
		if !s.stats.ECM {
			return
		}
		if s.tries >= 15 {
			s.err = ErrTimeout
			return
		}
		s.tries++
		s.command(rr, waitMCF)
	case mcf:
		s.tries = 0
		if s.stats.ECM {
			s.ecm.advance(s.end != 0)
			if s.end == 0 {
				s.enter(sendPage)
				return
			}
		}
		s.stats.Pages++
		switch s.end {
		case mps:
			s.enter(sendPage)
		case eom:
			s.enter(waitDIS)
		default:
			s.command(dcn, finish)
		}
	case rtn:
		if s.stats.ECM {
			s.err = ErrPage
		} else {
			s.retry(ErrPage)
		}
	case crp:
		s.retry(ErrProtocol)
	}
}
