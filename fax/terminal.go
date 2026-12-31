package fax

import (
	"math/bits"

	bt "baudtone"
	"baudtone/t38"
)

// Terminal drives a T.30 session with T.38 IFP messages instead of PCM.
// Call Tick every 20 ms of real or simulated time. As with Session, serialize
// all calls. The transport is responsible for ordering and deduplication.
type Terminal struct {
	s       *Session
	version int
	packet  [64]byte
	chunk   [36]byte
	frame   []byte
	rcps    int
	silence bool
	rx      [260]byte
	n       int
	bad     bool
}

// T38 switches a new session to transferred-TCF fax relay, version 0 or 1.
// Use the returned terminal exclusively for I/O and the session for results.
func (s *Session) T38(version int) (*Terminal, error) {
	if version < 0 || version > 1 || s.relay || s.ticks != 0 || s.state != ced && s.state != waitDIS {
		return nil, bt.ErrConfig
	}
	s.relay = true
	return &Terminal{s: s, version: version}, nil
}

func (s *Session) modem() byte {
	switch s.stats.Modulation {
	case V17:
		return t38.V17_7200 + byte(s.stats.BitRate/2400-3)
	case V29:
		return t38.V29_7200 + byte(s.stats.BitRate/2400-3)
	default:
		return t38.V27ter2400 + byte(s.stats.BitRate/2400-1)
	}
}

func (t *Terminal) indicator(v byte) []byte { return t38.AppendIndicator(t.packet[:0], v) }
func (t *Terminal) data(modem, kind byte, data []byte) []byte {
	return t38.AppendData(t.packet[:0], t.version, modem, kind, data)
}

// Tick returns at most one IFP, valid until the next tick. A nil slice
// means no transmission. Training delays allow an audio gateway to keep up.
func (t *Terminal) Tick() []byte {
	s := t.s
	if t.silence {
		t.silence = false
		return t.indicator(t38.NoSignal)
	}
	const block = sampleRate / 50
	if !s.advance(block) {
		return nil
	}
	switch s.state {
	case waitDIS:
		if s.stats.Pages == 0 && s.ticks == block {
			return t.indicator(t38.CNG)
		}
	case ced:
		if s.ticks == sampleRate/5 {
			return t.indicator(t38.CED)
		}
		if s.ticks >= 3*sampleRate {
			s.command(dis, waitDCS)
			return t.indicator(t38.NoSignal)
		}
	case renegotiate:
		s.command(dis, waitDCS)
	case control:
		if s.ticks == block {
			t.frame = s.message[:s.messageLen]
			s.delay = sampleRate
			return t.indicator(t38.V21Preamble)
		}
		return t.hdlc(t38.V21, 1)
	case sendPage, sendTCF:
		modem := s.modem()
		if s.ticks == block {
			t.rcps = 0
			indicator := modem + 3
			ms := [...]int{0, 950, 710, 235, 235, 140, 140, 140, 140}[modem]
			if modem >= t38.V17_7200 {
				indicator = t38.V17_7200Short + 2*(modem-t38.V17_7200)
				if s.state == sendTCF {
					indicator++
					ms = 1400
				}
			}
			if s.state == sendPage && s.stats.ECM {
				ms += 200
			}
			s.delay = ms * sampleRate / 1000
			return t.indicator(indicator)
		}
		octets := s.stats.BitRate / 400
		if s.state == sendPage && s.stats.ECM {
			return t.hdlc(modem, octets)
		}
		return t.nonECM(modem, octets)
	case finish:
		if s.ticks >= sampleRate/4 {
			s.enter(done)
		}
	}
	return nil
}

func (t *Terminal) hdlc(modem byte, limit int) []byte {
	s := t.s
	if t.frame == nil && modem != t38.V21 {
		t.frame = s.ecm.nextFrame(s)
		if t.frame == nil {
			t.rcps++
			t.frame = rcpFrame[:]
		}
	}
	if len(t.frame) > 0 {
		n := min(limit, len(t.frame))
		for i, v := range t.frame[:n] {
			t.chunk[i] = bits.Reverse8(v)
		}
		t.frame = t.frame[n:]
		return t.data(modem, t38.HDLCData, t.chunk[:n])
	}
	t.frame = nil
	if modem == t38.V21 {
		s.enter(s.after)
	} else if t.rcps == 3 {
		s.endBurst()
	} else {
		return t.data(modem, t38.FCSOK, nil)
	}
	t.silence = true
	return t.data(modem, t38.FCSOKEnd, nil)
}

var rcpFrame = [3]byte{0xff, 0x03, 0x86}

func (t *Terminal) nonECM(modem byte, n int) []byte {
	s := t.s
	clear(t.chunk[:n])
	if s.state == sendTCF {
		s.nbits += n * 8
		if s.nbits >= s.stats.BitRate*3/2 {
			s.endBurst()
			t.silence = true
			return t.data(modem, t38.NonECMEnd, t.chunk[:n])
		}
	} else {
		for i := range n * 8 {
			b := s.imageBit()
			if b == endOfImage {
				s.endBurst()
				t.silence = true
				return t.data(modem, t38.NonECMEnd, t.chunk[:(i+7)/8])
			}
			t.chunk[i/8] |= b << (7 - i%8)
		}
	}
	return t.data(modem, t38.NonECMData, t.chunk[:n])
}

func (t *Terminal) missing() {
	s := t.s
	t.bad = true
	if s.state == readTCF {
		s.zeros = 0
	}
	if s.state == readPage && !s.stats.ECM {
		s.image.bad = true
	}
}

// ReceiveIFP processes a single ordered message. Set gap to the number
// of unrecoverable missing messages immediately preceding it.
func (t *Terminal) ReceiveIFP(ifp []byte, gap int) error {
	s := t.s
	if s.Done() {
		return nil
	}
	p, err := t38.Parse(ifp, t.version)
	if gap > 0 || err != nil {
		t.missing()
	}
	if err != nil {
		return err
	}
	if p.Count == 0 {
		if p.Indicator == t38.V21Preamble && s.state == readPage && s.nbits != 0 {
			s.enter(waitEnd)
		}
		t.n, t.bad = 0, false
		return nil
	}
	for _, f := range p.Fields[:p.Count] {
		if p.Modem != t38.V21 {
			if s.state != readTCF && s.state != readPage || p.Modem != s.modem() {
				continue
			}
			if s.state == readPage {
				s.ticks = 0
			}
		}
		if f.Type >= t38.NonECMData {
			if p.Modem == t38.V21 || s.state == readPage && s.stats.ECM {
				continue
			}
			for _, v := range f.Data {
				for i := range 8 {
					s.dataReceived(v >> (7 - i) & 1)
				}
			}
			if f.Type == t38.NonECMEnd {
				if s.state == readTCF {
					s.checkTraining()
				} else {
					s.enter(waitEnd)
				}
			}
			continue
		}
		if p.Modem != t38.V21 && (s.state != readPage || !s.stats.ECM) {
			continue
		}
		if len(f.Data) > len(t.rx)-t.n {
			t.bad = true
		} else {
			for _, v := range f.Data {
				t.rx[t.n] = bits.Reverse8(v)
				t.n++
			}
		}
		if f.Type == t38.HDLCData {
			continue
		}
		if !t.bad && t.n >= 3 && (f.Type == t38.FCSOK || f.Type == t38.FCSOKEnd) {
			frame := t.rx[:t.n]
			if p.Modem == t38.V21 {
				s.handle(frame)
			} else {
				s.ecm.receive(frame)
				s.nbits += 8 * t.n
			}
		}
		t.n, t.bad = 0, false
		if p.Modem != t38.V21 && (f.Type == t38.HDLCEnd || f.Type == t38.FCSOKEnd || f.Type == t38.FCSBadEnd) {
			s.enter(waitEnd)
		}
	}
	return nil
}
