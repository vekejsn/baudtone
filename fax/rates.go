package fax

// Modulation distinguishes the two modems that can run at 7200/9600 bps.
type Modulation uint8

const (
	V27ter Modulation = iota
	V29
	V17
)

type mode struct {
	mod  Modulation
	rate int
	dcs  byte
}

// T.30 DCS bits 11..14, in fallback order.
var modes = [...]mode{
	{V17, 14400, 0x20}, {V17, 12000, 0x28},
	{V17, 9600, 0x24}, {V29, 9600, 0x04},
	{V17, 7200, 0x2c}, {V29, 7200, 0x0c},
	{V27ter, 4800, 0x08}, {V27ter, 2400, 0},
}

func (s *Session) selectMode(i int) {
	s.mode = i
	s.stats.BitRate = modes[i].rate
	s.stats.Modulation = modes[i].mod
}

func (s *Session) choose(start int) bool {
	for i := start; i < len(modes); i++ {
		m := modes[i]
		if s.config.MaxBitRate != 0 && m.rate > s.config.MaxBitRate {
			continue
		}
		switch m.mod {
		case V17:
			if s.config.DisableV17 || s.caps[1]&0x2c != 0x2c {
				continue
			}
		case V29:
			if s.caps[1]&4 == 0 {
				continue
			}
		case V27ter:
			if m.rate == 4800 && s.caps[1]&8 == 0 {
				continue
			}
		}
		s.selectMode(i)
		return true
	}
	return false
}

func (s *Session) acceptMode(code byte) bool {
	for i, m := range modes {
		if m.dcs == code && (m.mod != V17 || !s.config.DisableV17) && (s.config.MaxBitRate == 0 || m.rate <= s.config.MaxBitRate) {
			s.selectMode(i)
			return true
		}
	}
	return false
}
