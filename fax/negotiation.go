package fax

// DIS advertises each modem family as a unit. The optional seventh octet
// advertises ECM and, when allowed, MMR.
func (c Config) writeDIS(frame []byte) int {
	frame[4], frame[5] = 0xce, 0x78
	if !c.DisableV17 && (c.MaxBitRate == 0 || c.MaxBitRate == 14400) {
		frame[4] |= 0x20
	}
	if c.OneDimensional {
		frame[4] &^= 128
	}
	switch c.MaxBitRate {
	case 4800:
		frame[4] &^= 4
	case 2400:
		frame[4] &^= 12
	}
	if c.DisableECM {
		return 6
	}
	frame[5] |= 128
	frame[6] = 4
	if !c.OneDimensional {
		frame[6] |= 64
	}
	return 7
}

func (s *Session) acceptDIS(f []byte) {
	copy(s.caps[:], f[3:])
	s.fine = s.pages[s.stats.Pages].Fine
	s.stats.ECM = !s.config.DisableECM && len(f) > 6 && f[6]&4 != 0
	s.stats.Encoding = MH
	if !s.config.OneDimensional {
		if f[4]&128 != 0 {
			s.stats.Encoding = MR
		}
		if s.stats.ECM && f[6]&64 != 0 {
			s.stats.Encoding = MMR
		}
	}
	s.ecm.reset(f[3]&64 != 0)
	if f[4]&2 == 0 || s.fine && f[4]&64 == 0 {
		s.err = ErrDocument
		return
	}
	s.choose(0)
	s.command(dcs, sendTCF)
}

func (s *Session) writeDCS(frame []byte) int {
	frame[4] = 2 | modes[s.mode].dcs
	if s.fine {
		frame[4] |= 64
	}
	if s.stats.Encoding == MR {
		frame[4] |= 128
	}
	if s.stats.ECM {
		frame[5] = 0xf0 | (s.caps[2] & 12)
		frame[6] = 4
		if s.ecm.size == 64 {
			frame[6] |= 8
		}
		if s.stats.Encoding == MMR {
			frame[6] |= 64
		}
		s.minBits = 0
		return 7
	}

	// Non-ECM lines need fill bits to meet the receiver's minimum scan
	// time. Translate the DIS time code for the selected resolution.
	times := [8]byte{0, 1, 2, 0, 4, 4, 2, 7}
	if s.fine {
		times = [8]byte{0, 1, 2, 2, 4, 0, 1, 7}
	}
	code := times[s.caps[2]>>4&7]
	ms := [8]int{20, 5, 10, 0, 40, 0, 0, 0}
	frame[5] = code<<4 | (s.caps[2] & 12)
	s.minBits = ms[code] * s.stats.BitRate / 1000
	return 6
}

func (s *Session) acceptDCS(f []byte) {
	s.end = 0
	if f[4]&2 == 0 || !s.acceptMode(f[4]&0x3c) || f[5]&3 != 0 || len(f) > 6 && f[6]&2 != 0 {
		s.err = ErrProtocol
		return
	}
	s.fine = f[4]&64 != 0
	s.stats.ECM = len(f) > 6 && f[6]&4 != 0
	s.stats.Encoding = MH
	if f[4]&128 != 0 {
		s.stats.Encoding = MR
	}
	if len(f) > 6 && f[6]&64 != 0 {
		if !s.stats.ECM {
			s.err = ErrProtocol
			return
		}
		s.stats.Encoding = MMR
	}
	s.ecm.reset(len(f) > 6 && f[6]&8 != 0)
	if s.config.DisableECM && s.stats.ECM || s.config.OneDimensional && s.stats.Encoding != MH {
		s.err = ErrProtocol
		return
	}
	s.tries = 0
	s.enter(readTCF)
}
