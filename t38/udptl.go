package t38

import "encoding/binary"

const MaxDatagram = 1200

// Encoder sends a primary IFP and up to two previous messages, newest
// first. MaxSize limits the entire datagram; zero selects MaxDatagram.
type Encoder struct {
	MaxSize int
	seq     uint16
	history [2][MaxDatagram]byte
	n       [2]int
	buf     [MaxDatagram]byte
}

func octets(dst, data []byte) []byte {
	n := len(data)
	if n < 128 {
		dst = append(dst, byte(n))
	} else {
		dst = binary.BigEndian.AppendUint16(dst, 0x8000|uint16(n))
	}
	return append(dst, data...)
}

// Encode returns a datagram valid until the next call.
func (e *Encoder) Encode(ifp []byte) ([]byte, error) {
	limit := e.MaxSize
	if limit == 0 || limit > MaxDatagram {
		limit = MaxDatagram
	}
	if len(ifp) == 0 || len(ifp)+6 > limit {
		return nil, ErrPacket
	}
	b := octets(binary.BigEndian.AppendUint16(e.buf[:0], e.seq), ifp)
	b = append(b, 0, 0) // CHOICE secondary-ifp-packets, count
	count := len(b) - 1
	for i, n := range e.n {
		if n == 0 || len(b)+2+n > limit {
			break
		}
		b = octets(b, e.history[i][:n])
		b[count]++
	}
	e.n[1] = copy(e.history[1][:], e.history[0][:e.n[0]])
	e.n[0] = copy(e.history[0][:], ifp)
	e.seq++
	return b, nil
}

func readOctets(b []byte) ([]byte, []byte) {
	if len(b) == 0 {
		return nil, nil
	}
	n := int(b[0])
	b = b[1:]
	if n >= 128 {
		if n >= 192 || len(b) == 0 {
			return nil, nil
		}
		n = (n&63)<<8 | int(b[0])
		b = b[1:]
	}
	if n == 0 || n > len(b) {
		return nil, nil
	}
	return b[:n], b[n:]
}

// Decoder tracks the receive sequence number and cumulative datagram
// statistics. Its zero value is ready to use for a new call.
type Decoder struct {
	next                        uint16
	started                     bool
	Recovered, Lost, Duplicates uint64
}

// Decode validates the complete datagram, then delivers new IFP messages
// in sequence order. A gap reports missing packets before this message.
// The callback receives slices of b; copy them if retaining them after b
// is reused. Late or duplicate datagrams do not invoke the callback.
func (d *Decoder) Decode(b []byte, deliver func(ifp []byte, gap int)) error {
	if len(b) < 6 || len(b) > MaxDatagram {
		return ErrPacket
	}
	seq := binary.BigEndian.Uint16(b)
	var msgs [17][]byte
	msgs[0], b = readOctets(b[2:])
	if len(b) < 2 || b[0] != 0 || int(b[1]) >= len(msgs) {
		return ErrPacket
	}
	n := int(b[1])
	b = b[2:]
	for i := 1; i <= n; i++ {
		msgs[i], b = readOctets(b)
		if msgs[i] == nil {
			return ErrPacket
		}
	}
	if len(b) != 0 {
		return ErrPacket
	}
	if !d.started {
		d.started = true
		d.next = seq - uint16(n)
	}
	missing := int(int16(seq - d.next))
	if missing < 0 {
		d.Duplicates++
		return nil
	}
	recovered := min(missing, n)
	gap := missing - recovered
	d.Recovered += uint64(recovered)
	d.Lost += uint64(gap)
	d.next = seq + 1
	for i := recovered; i >= 0; i-- {
		deliver(msgs[i], gap)
		gap = 0
	}
	return nil
}
