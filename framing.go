package baudtone

import (
	"time"

	"baudtone/serial"
	"baudtone/v42"
)

type queue struct {
	data    []byte
	head, n int
}

func (q *queue) push(b byte) bool {
	if q.n == len(q.data) {
		return false
	}
	q.data[(q.head+q.n)%len(q.data)] = b
	q.n++
	return true
}
func (q *queue) pop() byte {
	v := q.data[q.head]
	q.head++
	if q.head == len(q.data) {
		q.head = 0
	}
	q.n--
	return v
}

func (q *queue) read(dst []byte) int {
	n := min(len(dst), q.n)
	if n == 0 {
		return 0
	}
	first := copy(dst[:n], q.data[q.head:])
	copy(dst[first:n], q.data)
	q.head += n
	if q.head >= len(q.data) {
		q.head -= len(q.data)
	}
	q.n -= n
	return n
}

func (m *modem) Write(data []byte) (int, error)     { return m.write(data, false) }
func (m *modem) WriteBits(data []byte) (int, error) { return m.write(data, true) }
func (m *modem) write(data []byte, raw bool) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if raw != m.cfg.RawBits {
		return 0, ErrMode
	}
	if err := m.start(); err != nil {
		return 0, err
	}
	q := &m.output
	n := min(len(data), len(q.data)-q.n)
	var err error
	if n < len(data) {
		err = ErrFull
	}
	if raw {
		// Check the first unqueued bit too: invalid input takes
		// precedence over a full queue at that position.
		for i, b := range data[:min(n+1, len(data))] {
			if b > 1 {
				n, err = i, ErrConfig
				break
			}
		}
	}
	at := (q.head + q.n) % len(q.data)
	first := copy(q.data[at:], data[:n])
	copy(q.data, data[first:n])
	q.n += n
	return n, err
}
func (m *modem) ReadAvailable(dst []byte) (int, error) { return m.read(dst, false) }
func (m *modem) ReadBits(dst []byte) (int, error)      { return m.read(dst, true) }
func (m *modem) read(dst []byte, raw bool) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if raw != m.cfg.RawBits {
		return 0, ErrMode
	}
	if m.state == Closed {
		return 0, ErrClosed
	}
	n := m.input.read(dst)
	if m.link != nil {
		extra := m.link.Read(dst[n:])
		n += extra
		m.stats.RxBytes += uint64(extra)
		m.drainLink()
	}
	if n == 0 && m.state == Disconnected {
		return 0, ErrDisconnected
	}
	return n, nil
}
func (m *modem) SendBreak(d time.Duration) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cfg.RawBits || m.cfg.Link != NoLink {
		return ErrMode
	}
	if d <= 0 || d > time.Hour {
		return ErrConfig
	}
	if err := m.start(); err != nil {
		return err
	}
	// V.22bis can still fall back to 1200 bps before the next frame.
	m.pendingBreak = d
	return nil
}
func (m *modem) TxIdle() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.retrainUntil == 0 && m.output.n == 0 && !m.sending && m.pendingBreak == 0 && m.breakBits == 0 &&
		m.stats.TxSamples >= m.tail && (m.link == nil || m.link.Idle())
}

func (m *modem) source(dst []byte) int {
	n := m.output.read(dst)
	m.stats.TxBytes += uint64(n)
	return n
}

func (m *modem) drainLink() {
	q := &m.input
	for q.n < len(q.data) {
		i := (q.head + q.n) % len(q.data)
		n := m.link.Read(q.data[i : i+min(len(q.data)-i, len(q.data)-q.n)])
		if n == 0 {
			break
		}
		q.n += n
		m.stats.RxBytes += uint64(n)
	}
}

func (m *modem) checkLink() error {
	if m.link == nil {
		return nil
	}
	if err := m.link.Err(); err != nil {
		m.state = Disconnected
		if err == v42.ErrTimeout {
			err = ErrTimeout
		}
		if err == v42.ErrClosed {
			err = ErrDisconnected
		}
		m.event(LinkFailed, err)
		return err
	}
	if m.state != Connected && m.retrainUntil == 0 && m.link.Connected() {
		m.state = Connected
		m.event(LinkEstablished, nil)
		m.event(ConnectionEstablished, nil)
	}
	return nil
}

func (m *modem) nextBit() byte {
	if m.link != nil {
		if m.stats.TxSamples < m.leadEnd || m.stats.TxBitRate == 0 {
			return 1
		}
		m.stats.TxBits++
		return m.link.NextBit(m.source)
	}
	if m.stats.TxSamples < m.leadEnd || (m.cfg.Training.WaitCarrier && m.state != Connected) {
		return 1
	}
	if m.left == 0 {
		if d := m.pendingBreak; d != 0 {
			m.breakBits = max(m.cfg.Serial.Width(), int((d*time.Duration(m.txBitRate)+time.Second-1)/time.Second))
			m.pendingBreak = 0
		}
		m.sending = m.breakBits > 0 || m.output.n > 0
		if m.breakBits > 0 {
			m.breakBits--
			if m.breakBits == 0 {
				m.word = 3
				m.left = 2
			}
			return 0
		}
		if m.output.n == 0 {
			return 1
		}
		b := m.output.pop()
		if m.cfg.RawBits {
			m.stats.TxBits++
			return b
		}
		m.word = m.cfg.Serial.Encode(b)
		m.left = m.cfg.Serial.Width()
		m.stats.TxBytes++
	}
	b := byte(m.word & 1)
	m.word >>= 1
	m.left--
	m.stats.TxBits++
	return b
}

func (m *modem) accept(b byte) {
	m.stats.RxBits++
	if m.link != nil {
		if m.link.ReceiveBit(b) {
			m.drainLink()
		}
		return
	}
	if !m.cfg.RawBits {
		v, res := m.decoder.Push(b)
		switch res {
		case serial.More:
			return
		case serial.FramingError:
			m.stats.FramingErrors++
			m.event(FramingError, nil)
			return
		case serial.ParityError:
			m.stats.ParityErrors++
			m.event(ParityError, nil)
			return
		case serial.Break:
			m.stats.Breaks++
			m.event(BreakDetected, nil)
			return
		}
		b = v
		m.stats.RxBytes++
	}
	if !m.input.push(b) {
		m.stats.Overflows++
		m.event(BufferOverflow, ErrFull)
	}
}
