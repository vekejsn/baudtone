package hayes

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

type profile struct {
	echo, quiet, numeric                 bool
	extended                             int
	auto, rings, escapeChar, wait, guard int
}

func (m *modem) defaults() {
	m.profile = profile{echo: true, extended: 4, auto: m.cfg.AutoAnswer, escapeChar: '+', wait: 50, guard: 50}
}

type code int

const (
	ok code = iota
	connect
	ring
	noCarrier
	badCommand
	_ // CONNECT 1200
	noDialTone
	busy
	noAnswer
)

var messages = [...]string{"OK", "CONNECT", "RING", "NO CARRIER", "ERROR", "", "NO DIALTONE", "BUSY", "NO ANSWER"}

var connectCodes = map[int]code{
	1200: 5, 2400: 10, 4800: 11, 9600: 12, 7200: 13, 12000: 14, 14400: 15,
}

func (m *modem) report(c code) {
	if m.quiet {
		return
	}
	if c == busy && m.extended < 3 || c == noDialTone && m.extended != 2 && m.extended != 4 {
		c = noCarrier
	}
	text := messages[c]
	if c == connect && m.extended > 0 {
		rate := m.call.Rate
		if line, ok := m.call.ReadWriteCloser.(interface{ LineRate() int }); ok {
			rate = line.LineRate()
		}
		if result, ok := connectCodes[rate]; ok {
			c = result
			text += " " + strconv.Itoa(rate)
		}
	}
	if m.numeric {
		m.write([]byte(strconv.Itoa(int(c)) + "\r"))
		return
	}
	m.write([]byte("\r\n" + text + "\r\n"))
}

// Only terminal-to-modem traffic contributes to escape guard time. Hold at
// most three candidate bytes, releasing invalid sequences in original order.
func (m *modem) data(b byte, now time.Time) {
	guard := time.Duration(m.guard) * 20 * time.Millisecond
	if int(b) == m.escapeChar && m.escapeChar < 128 && m.pluses < 3 &&
		(m.pluses != 0 || now.Sub(m.last) >= guard) {
		m.pluses++
		if m.escape != nil {
			m.escape.Stop()
		}
		if guard == 0 {
			// Zero disables the silence guards, but incomplete escapes
			// still need a limit so a lone '+' reaches the remote modem.
			if m.pluses == 3 {
				m.endGuard()
				return
			}
			guard = time.Second
		}
		m.escape = time.NewTimer(guard)
	} else {
		m.flushEscape()
		m.outbound = append(m.outbound, b)
	}
	m.last = now
}

func (m *modem) flushEscape() {
	if m.escape != nil {
		m.escape.Stop()
		m.escape = nil
	}
	for m.pluses > 0 {
		m.outbound = append(m.outbound, byte(m.escapeChar))
		m.pluses--
	}
}

func (m *modem) endGuard() {
	if m.pluses == 3 {
		m.online, m.pluses, m.escape = false, 0, nil
		m.report(ok)
	} else {
		m.flushEscape()
	}
}

func (m *modem) input(p []byte) {
	now := time.Now()
	for i, b := range p {
		if m.skipLF {
			m.skipLF = false
			if b == '\n' {
				continue
			}
		}
		if m.online {
			m.data(b, now)
			continue
		}
		if m.setup != nil {
			// A keypress during call setup aborts it.
			m.hangup()
			m.report(noCarrier)
			return
		}
		if b == 8 || b == 127 {
			if len(m.command) > 0 {
				m.command = m.command[:len(m.command)-1]
				if m.echo {
					m.write([]byte("\b \b"))
				}
			}
			continue
		}
		if m.echo {
			m.write([]byte{b})
		}
		switch b {
		case '\r', '\n':
			m.skipLF = b == '\r'
			if m.overflow {
				m.report(badCommand)
			} else if len(m.command) > 0 {
				m.previous = string(m.command)
				m.execute(m.previous)
			}
			if b == '\r' && i+1 < len(p) && p[i+1] == '\n' {
				m.skipLF = true
			}
			m.overflow = false
			m.command = m.command[:0]
		default:
			if len(m.command) >= 256 {
				m.overflow = true
				continue
			}
			m.command = append(m.command, b)
			if len(m.command) == 2 && b == '/' && (m.command[0] == 'A' || m.command[0] == 'a') {
				m.command = m.command[:0]
				m.execute(m.previous)
			}
		}
	}
}

func number(s string) (int, string) {
	n := 0
	for len(s) > 0 && s[0] >= '0' && s[0] <= '9' {
		n = min(256, n*10+int(s[0]-'0'))
		s = s[1:]
	}
	return n, s
}

func (m *modem) register(s string) (string, bool) {
	index, rest := number(s)
	if len(rest) == 0 || rest == s {
		return "", false
	}
	reg := map[int]*int{0: &m.auto, 1: &m.rings, 2: &m.escapeChar, 7: &m.wait, 12: &m.guard}[index]
	if reg == nil {
		return "", false
	}
	switch rest[0] {
	case '?':
		m.write([]byte(fmt.Sprintf("\r\n%03d\r\n", *reg)))
		return rest[1:], true
	case '=':
		v, tail := number(rest[1:])
		if tail == rest[1:] || v > 255 || index == 1 || index == 7 && v == 0 {
			return "", false
		}
		*reg = v
		return tail, true
	}
	return "", false
}

// execute parses concatenated basic commands. Dial consumes the remainder
// verbatim because the user part of a SIP URI is case-sensitive.
func (m *modem) execute(line string) {
	line = strings.TrimSpace(line)
	if len(line) < 2 || !strings.EqualFold(line[:2], "AT") {
		m.report(badCommand)
		return
	}
	s := line[2:]
	for len(s) > 0 {
		op := s[0]
		s = s[1:]
		if op >= 'a' && op <= 'z' {
			op -= 'a' - 'A'
		}
		switch op {
		case ' ', '\t':
			continue
		case 'S':
			var valid bool
			s, valid = m.register(s)
			if !valid {
				m.report(badCommand)
				return
			}
			continue
		case 'D':
			if m.call != nil || m.offer != nil {
				m.report(badCommand)
				return
			}
			dest := strings.TrimSpace(s)
			if len(dest) > 0 && strings.ContainsRune("TtPp", rune(dest[0])) {
				dest = strings.TrimSpace(dest[1:])
			}
			if dest == "" {
				m.report(badCommand)
				return
			}
			if m.cfg.Line == nil {
				m.report(noDialTone)
				return
			}
			m.begin(func(ctx context.Context) (*Call, error) { return m.cfg.Line.Dial(ctx, dest) })
			return
		case 'A':
			if len(s) != 0 || m.call != nil {
				m.report(badCommand)
				return
			}
			if m.offer == nil {
				m.report(noCarrier)
				return
			}
			m.answer()
			return
		case '&':
			if len(s) == 0 || (s[0] != 'F' && s[0] != 'f') {
				m.report(badCommand)
				return
			}
			s = s[1:]
		}
		var v int
		v, s = number(s)
		switch {
		case op == 'E' && v <= 1:
			m.echo = v == 1
		case op == 'V' && v <= 1:
			m.numeric = v == 0
		case op == 'Q' && v <= 1:
			m.quiet = v == 1
		case op == 'X' && v <= 4:
			m.extended = v
		case op == 'I' && v == 0:
			m.write([]byte("\r\nBaudTone\r\n"))
		case op == 'H' && v == 0:
			m.hangup()
		case (op == 'Z' || op == '&') && v == 0:
			m.hangup()
			m.defaults()
		case op == 'O' && v == 0 && s == "":
			if m.call == nil {
				m.report(noCarrier)
			} else {
				m.resume()
			}
			return
		default:
			m.report(badCommand)
			return
		}
	}
	m.report(ok)
}
