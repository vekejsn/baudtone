package baudtone

import (
	"bytes"
	"slices"
)

// V.8 has one capability bit per family, not per rate. The selected
// family's training exchange determines whether both ends support "bis".
type v8Modes byte

const (
	mode32 v8Modes = 1 << iota
	mode22
	mode23
	mode21
)

func family(s Standard) v8Modes {
	switch s {
	case V21:
		return mode21
	case V23:
		return mode23
	case V22, V22bis:
		return mode22
	}
	if _, ok := v32Profiles[s]; ok {
		return mode32
	}
	return 0
}

// SetMaxRate replaces an Auto modem's Standards with the default families
// capped at 1200, 2400, 4800, 7200, 9600, 12000 or 14400 bit/s. Set Link
// first: only unprotected calls include V.23 and V.21. Zero clears the cap.
func (c *Config) SetMaxRate(rate int) error {
	if c.Standard != Auto {
		return ErrConfig
	}
	if rate == 0 {
		c.Standards = nil
		return nil
	}
	offer := make([]Standard, 0, 4)
	switch rate {
	case 1200:
		offer = append(offer, V22)
	case 2400:
		offer = append(offer, V22bis)
	default:
		for s, p := range v32Profiles {
			if p.bis && p.maxRate == rate {
				offer = append(offer, s, V22bis)
				break
			}
		}
		if len(offer) == 0 {
			return ErrConfig
		}
	}
	if c.Link == NoLink {
		offer = append(offer, V23, V21)
	}
	c.Standards = offer
	return nil
}

func (c *Config) initV8() error {
	if c.SampleRate != 8000 || c.Training.Immediate || c.Training.BypassHandshake || c.Training.AnswerTone != 0 {
		return ErrConfig
	}
	if c.Standards == nil {
		if err := c.SetMaxRate(14400); err != nil {
			return err
		}
	} else {
		c.Standards = slices.Clone(c.Standards)
	}
	bis := false
	for _, s := range c.Standards {
		f := family(s)
		if f == 0 || (c.Link != NoLink && f&(mode21|mode23) != 0) {
			return ErrConfig
		}
		bis = bis || v32Profiles[s].bis
	}
	if len(c.Standards) == 0 || c.Training.AutoRetrain && !bis {
		return ErrConfig
	}
	c.Training.WaitCarrier = true
	return nil
}

// Prefer the highest common family regardless of local list order.
func (c Config) profile(common v8Modes) Standard {
	var best Standard
	for _, s := range c.Standards {
		f := family(s)
		if common&f == 0 {
			continue
		}
		if best == 0 || f < family(best) {
			best = s
		} else if f == family(best) {
			a, b := v32Profiles[s], v32Profiles[best]
			if s == V22bis || a.bis && !b.bis || a.bis == b.bis && a.maxRate > b.maxRate {
				best = s
			}
		}
	}
	return best
}

const (
	menuSync = 0xe0
	dataCall = 0xc1 // V-series data, call function category
	lapm     = 0x2a // V.42, protocol category
)

// CM and JM use the same encoding. The JM echoes the number of modulation
// octets in the CM. Unsupported extension bits are always clear.
func menu(modes v8Modes, link bool, octets int) []byte {
	b := []byte{menuSync, dataCall, 0x05, 0x10 | byte(modes&(mode32|mode22))}
	if octets >= 3 {
		b = append(b, 0x10|byte(modes&mode23)|byte(modes&mode21)<<4)
	}
	for i := 3; i < octets; i++ {
		b = append(b, 0x10)
	}
	if link {
		b = append(b, lapm)
	}
	return b
}

func parseMenu(b []byte) (modes v8Modes, link bool, octets int) {
	if len(b) < 3 || b[0] != dataCall || b[1]&0x1f != 0x05 {
		return
	}
	octets = 1
	b = b[2:]
	for len(b) > 0 && b[0]&0x38 == 0x10 {
		octets++
		switch octets {
		case 2:
			modes = v8Modes(b[0] & 3)
		case 3:
			modes |= v8Modes(b[0]&4 | (b[0]&0x80)>>4)
		}
		b = b[1:]
	}
	for _, category := range b {
		if category&0x1f == 0x0a {
			link = category == lapm
		}
	}
	return
}

// A menu has no length field or CRC. Delimit it with the next ten marks
// and sync octet, and require two identical, correctly framed copies.
type menuReader struct {
	bits            uint32
	synced          bool
	count, n, lastN int
	buf, last       [32]byte
}

func (r *menuReader) push(bit byte) []byte {
	r.bits = r.bits>>1 | uint32(bit)<<29
	r.count++
	if r.bits>>10 == 0xf03ff { // ten marks followed by 8N1 0xe0, LSB first
		if !r.synced || r.count != 20 {
			r.n = 0
		}
		match := r.n > 0 && bytes.Equal(r.buf[:r.n], r.last[:r.lastN])
		r.lastN = copy(r.last[:], r.buf[:r.n])
		r.synced, r.n, r.count = true, 0, 0
		if match {
			return r.last[:r.lastN]
		}
		return nil
	}
	if !r.synced {
		return nil
	}
	if r.count == 10 {
		word := r.bits >> 20
		if word == 0x3ff {
			return nil // potential next preamble
		}
		if word&0x201 != 0x200 || r.n == len(r.buf) {
			r.synced, r.n, r.lastN = false, 0, 0
			return nil
		}
		r.buf[r.n] = byte(word >> 1)
		r.n++
		r.count = 0
	}
	return nil
}
