package fax

import (
	"baudtone/modulation/v17"
	"baudtone/modulation/v27ter"
	"baudtone/modulation/v29"
)

// Each fast burst is either a training check or image data. ECM can
// span several bursts, so only reset the raster at a page boundary.
func (s *Session) startReceive() {
	if !s.relay {
		switch s.stats.Modulation {
		case V17:
			s.tcmRx = v17.NewReceiver(s.stats.BitRate, s.state == readPage)
		case V29:
			s.qamRx = v29.NewReceiver(s.stats.BitRate)
		default:
			s.fastRx = v27ter.NewReceiver(s.stats.BitRate)
		}
	}
	s.nbits, s.zeros, s.longest, s.energy, s.quiet = 0, 0, 0, 0, 0
	if s.state == readTCF {
		s.timeout = 4 * sampleRate
		return
	}
	s.timeout = 10 * sampleRate
	if !s.stats.ECM || s.ecm.freshPage() {
		s.image = imageRx{
			mr:   s.stats.Encoding == MR,
			page: Page{Fine: s.fine, Pixels: make([]byte, 0, Stride*maxRows)},
		}
	}
}

func (s *Session) startTransmit() {
	if !s.relay {
		switch s.stats.Modulation {
		case V17:
			s.tcmTx = v17.NewTransmitter(s.stats.BitRate, s.state == sendPage)
		case V29:
			s.qamTx = v29.NewTransmitter(s.stats.BitRate)
		default:
			s.fastTx = v27ter.NewTransmitter(s.stats.BitRate)
		}
	}
	s.nbits, s.tail = 0, 0
	if s.state == sendTCF {
		s.delay = sampleRate * 75 / 1000
		return
	}
	s.delay = sampleRate / 5
	if !s.stats.ECM || s.ecm.freshPage() {
		s.linePos, s.row, s.line.n = 0, 0, 0
	}
	if s.stats.ECM {
		s.ecm.start(s)
	}
}

const endOfImage byte = 2 // outside the range of a single bit

func (s *Session) dataBit() byte {
	if s.state == sendTCF {
		if s.nbits < 3*s.stats.BitRate/2 {
			s.nbits++
			return 0
		}
		s.tail++
		return 1
	}
	if s.stats.ECM {
		return s.ecm.bit(s)
	}
	b := s.imageBit()
	if b == endOfImage {
		s.tail++
		return 1
	}
	return b
}

// imageBit returns endOfImage after the return-to-control sequence.
func (s *Session) imageBit() byte {
	if s.linePos == s.line.n {
		p := s.pages[s.stats.Pages]
		switch {
		case s.row < p.Height():
			var ref []byte
			k := 2
			if s.fine {
				k = 4
			}
			if s.stats.Encoding == MMR || s.stats.Encoding == MR && s.row%k != 0 {
				ref = previous(p, s.row)
			}
			s.line.encode(p.Pixels[s.row*Stride:(s.row+1)*Stride], ref, s.stats.Encoding, s.minBits)
		case s.row == p.Height():
			s.line.n = 0
			markers := 6
			if s.stats.Encoding == MMR {
				markers = 2
			}
			for range markers {
				s.line.code(eol)
				if s.stats.Encoding == MR {
					s.line.code("1")
				}
			}
		default:
			return endOfImage
		}
		s.linePos = 0
		s.row++
	}
	s.linePos++
	return s.line.bits[s.linePos-1]
}

func (s *Session) dataReceived(b byte) {
	s.nbits++
	switch {
	case s.state == readTCF:
		if b == 0 {
			s.zeros++
			s.longest = max(s.longest, s.zeros)
		} else {
			s.zeros = 0
		}
	case s.stats.ECM:
		if f, _ := s.frame.Push(b); len(f) >= 3 {
			s.ecm.receive(f)
		}
	default:
		s.image.bit(b)
	}
}

func (s *Session) checkTraining() {
	if s.longest >= s.stats.BitRate {
		s.command(cfr, readPage)
	} else {
		s.command(ftt, waitDCS)
	}
}

func (s *Session) endBurst() {
	if s.state == sendTCF {
		s.enter(waitCFR)
		return
	}
	next := s.stats.Pages + 1
	switch {
	case s.stats.ECM && !s.ecm.last:
		s.end = 0
	case next >= len(s.pages):
		s.end = eop
	case s.pages[next].Fine != s.fine:
		s.end = eom
	default:
		s.end = mps
	}
	if s.stats.ECM {
		s.command(pps, waitMCF)
	} else {
		s.command(s.end, waitMCF)
	}
	s.delay = sampleRate * 75 / 1000
}
