// Package v42 implements the bit-synchronous LAPM data link with optional
// V.42bis negotiation. Advance each direction once per physical data bit.
// Timers use the transmit clock. The caller serializes access to a Link.
package v42

import (
	"errors"

	"baudtone/internal/hdlc"
	"baudtone/v42bis"
)

const (
	maxInfo    = 128
	window     = 15
	maxRetries = 5

	rr    = 0x01
	rnr   = 0x05
	rej   = 0x09
	sabme = 0x6f
	ua    = 0x63
	disc  = 0x43
	dm    = 0x0f
	xid   = 0xaf
	pf    = 0x10
)

type state uint8

const (
	detect state = iota
	answerPattern
	flags
	negotiate
	establish
	active
	closing
)

var (
	ErrTimeout  = errors.New("v42: detection or retry limit exceeded")
	ErrClosed   = errors.New("v42: peer disconnected")
	ErrProtocol = errors.New("v42: link protocol error")
)

// Stats reports information frames and negotiated compression per direction.
// TxFrames includes retries. Octet counts measure LAPM payloads on the wire,
// after any compression and before decompression, excluding duplicate data.
type Stats struct {
	TxFrames, RxFrames, BadFrames, Retransmissions uint64
	TxOctets, RxOctets                             uint64 // information bytes, excluding retransmissions
	TxCompression, RxCompression                   bool
}

type slot struct {
	payload [maxInfo]byte
	n       int
}

type transmitter struct {
	bits  [16 + 10*(maxInfo+5)]byte
	at, n int
}

func (t *transmitter) frame(p []byte) {
	t.n = len(hdlc.Frame(t.bits[:0], p))
}

// Link is one endpoint of a duplex LAPM connection. Construct it with New.
// The caller must serialize access and clock both directions even when idle.
type Link struct {
	caller, compression          bool
	cmd                          byte
	rate                         int
	state                        state
	err                          error
	stats                        Stats
	detect                       detector
	tx                           transmitter
	rx                           hdlc.Receiver
	clock, deadline              uint64
	retries, headRetries         int
	params                       parameters
	reply, replyPF               byte
	ack, final, reject, rejected bool
	poll, remoteBusy, localBusy  bool
	va, vs, vr                   byte // oldest unacknowledged, next to send, next expected
	resend                       byte
	replaying                    bool
	head                         int
	slots                        [window]slot
	encoder                      v42bis.Encoder
	decoder                      v42bis.Decoder
	raw                          [256]byte
	encoded                      [2*256 + 32]byte
	pending                      []byte
	decoded                      [(maxInfo + 1) * v42bis.MaxString]byte
	unread                       []byte
}

// New prepares a link. Set caller on the originating endpoint only.
// compression offers V.42bis but does not require the peer to accept it.
func New(caller, compression bool) *Link {
	l := &Link{caller: caller, compression: compression, cmd: 1}
	if caller {
		l.cmd = 3
	}
	return l
}

// Start sets the physical rate in bits per second after initial training.
// Call it once. Use Resume after subsequent retraining.
func (l *Link) Start(rate int) {
	l.rate = rate
	l.deadline = uint64(rate * 3 / 4)
}

// Resume discards partial HDLC frames after physical retraining. Keep the
// LAPM windows and compression dictionaries; replay unacknowledged frames
// from their original compressed payloads.
func (l *Link) Resume(rate int) {
	l.rate = rate
	l.tx = transmitter{}
	l.rx = hdlc.Receiver{}
	l.poll, l.rejected, l.reject = false, false, false
	l.ack = true
	l.resend, l.replaying = l.va, l.va != l.vs
	l.arm()
}

// Stats returns a snapshot without clearing counters.
func (l *Link) Stats() Stats { return l.stats }

// Connected reports whether LAPM has completed setup and remains active.
func (l *Link) Connected() bool { return l.state == active && l.err == nil }

// Err returns the terminal link error, or nil during setup and normal operation.
func (l *Link) Err() error { return l.err }

// Idle reports whether all bytes taken from the source have been acknowledged.
func (l *Link) Idle() bool { return l.va == l.vs && len(l.pending) == 0 }

// Read consumes received bytes. If the application stalls, advertise RNR
// rather than discarding frames or advancing the compression dictionary.
func (l *Link) Read(p []byte) int {
	n := copy(p, l.unread)
	l.unread = l.unread[n:]
	if len(l.unread) == 0 && l.localBusy {
		l.localBusy = false
		l.ack = true
	}
	return n
}

func (l *Link) arm() {
	// Allow two maximum length frames on a full-duplex 1200 bps line
	// plus propagation and scheduling delay.
	l.deadline = l.clock + uint64(l.rate+2*10*(maxInfo+5))
}

func (l *Link) protocol() {
	l.state = flags
	l.arm()
	if l.caller {
		// Give the peer time to finish all ten ADPs.
		l.deadline = l.clock + 360
	}
}

// NextBit advances the transmit clock and returns one bit for the physical
// scrambler. When the window has room, source fills up to len(dst) bytes
// and returns the count. Pass nil or return zero when no data is available.
func (l *Link) NextBit(source func(dst []byte) int) byte {
	if l.err != nil || l.rate == 0 {
		return 1
	}
	l.clock++
	switch l.state {
	case detect:
		if l.clock >= l.deadline {
			l.err = ErrTimeout
			return 1
		}
		if l.caller {
			return l.detect.bit(patterns[0])
		}
		return 1
	case answerPattern:
		if l.detect.position < 360 {
			return l.detect.bit(patterns[1])
		}
		l.protocol()
	}
	if l.tx.at == l.tx.n {
		l.tx.at, l.tx.n = 0, 0
		l.schedule(source)
		if l.tx.n == 0 {
			l.tx.n = len(hdlc.Flag(l.tx.bits[:0]))
		}
	}
	b := l.tx.bits[l.tx.at]
	l.tx.at++
	return b
}

func (l *Link) schedule(source func([]byte) int) {
	if l.reply != 0 {
		l.sendU(l.cmd^2, l.reply, l.replyPF)
		l.reply = 0
		return
	}
	if l.state == closing {
		l.err = ErrClosed
		return
	}
	if l.deadline != 0 && l.clock >= l.deadline {
		if l.state == flags && l.caller {
			l.state = establish
			if l.compression {
				l.state = negotiate
				l.params = parameters{3, v42bis.MaxCodes, v42bis.MaxString}
			}
		}
		if l.retries >= maxRetries {
			l.err = ErrTimeout
			return
		}
		l.retries++
		l.arm()
		switch l.state {
		case negotiate:
			l.sendU(l.cmd, xid, 0)
		case establish:
			l.sendU(l.cmd, sabme, pf)
		case active:
			l.poll = true
			l.sendS(l.cmd, 1)
		}
		return
	}
	if l.state != active {
		return
	}
	if l.ack {
		f := byte(0)
		if l.final {
			f = 1
		}
		l.sendS(l.cmd^2, f)
		l.ack, l.final, l.reject = false, false, false
		return
	}
	if l.remoteBusy || l.poll {
		return
	}
	count := int((l.vs - l.va) & 127)
	if l.replaying {
		// Go-back-N also replays frames behind the gap. The receiver
		// discards those until the gap closes, so charge only retries
		// of the oldest unacknowledged frame against the retry limit.
		if l.resend == l.va {
			if l.headRetries >= maxRetries {
				l.err = ErrTimeout
				return
			}
			l.headRetries++
		}
		l.stats.Retransmissions++
		l.sendI(l.resend, &l.slots[(l.head+int((l.resend-l.va)&127))%window])
		l.resend = (l.resend + 1) & 127
		l.replaying = l.resend != l.vs
		return
	}
	if count == window {
		return
	}
	s := &l.slots[(l.head+count)%window]
	if l.stats.TxCompression {
		if len(l.pending) == 0 && source != nil {
			n := source(l.raw[:])
			if n > 0 {
				l.pending = l.encoder.Encode(l.encoded[:0], l.raw[:n], true)
			}
		}
		s.n = copy(s.payload[:], l.pending)
		l.pending = l.pending[s.n:]
	} else if source != nil {
		s.n = source(s.payload[:])
	} else {
		return
	}
	if s.n == 0 {
		return
	}
	l.stats.TxOctets += uint64(s.n)
	l.sendI(l.vs, s)
	l.vs = (l.vs + 1) & 127
}

func (l *Link) sendU(address, control, bit byte) {
	var buf [maxInfo + 2]byte
	p := append(buf[:0], address, control|bit)
	if control == xid {
		p = l.params.appendXID(p)
	}
	l.tx.frame(p)
}

func (l *Link) sendS(address, bit byte) {
	control := byte(rr)
	if l.localBusy {
		control = rnr
	} else if l.reject {
		control = rej
	}
	l.tx.frame([]byte{address, control, l.vr<<1 | bit})
}

func (l *Link) sendI(seq byte, s *slot) {
	l.stats.TxFrames++
	var buf [maxInfo + 3]byte
	buf[0], buf[1], buf[2] = l.cmd, seq<<1, l.vr<<1
	copy(buf[3:], s.payload[:s.n])
	l.tx.frame(buf[:3+s.n])
	if l.deadline == 0 {
		l.arm()
	}
}

// ReceiveBit consumes one descrambled bit (0 or 1). When it returns true,
// drain application data with Read until it returns zero.
func (l *Link) ReceiveBit(b byte) bool {
	if l.err != nil || l.rate == 0 {
		return false
	}
	if l.state == detect {
		pattern := patterns[0]
		if l.caller {
			pattern = patterns[1]
		}
		if l.detect.push(b, pattern) {
			if l.caller {
				l.protocol()
			} else {
				l.state = answerPattern
			}
		}
	}
	frame, bad := l.rx.Push(b)
	if len(frame) > maxInfo+3 {
		frame, bad = nil, true
	}
	if bad && l.state == active {
		l.stats.BadFrames++
	}
	if l.state == detect && !l.caller && l.rx.Synced {
		l.protocol()
	}
	if frame == nil || frame[0]&0xfd != 1 {
		return false
	}
	command := frame[0] != l.cmd
	control := frame[1]
	if control&3 == 3 {
		l.receiveU(control, command, frame[2:])
		return false
	}
	if l.state != active || len(frame) < 3 {
		return false
	}
	final := frame[2]&1 != 0
	isI := control&1 == 0
	if isI && !command || !isI && (len(frame) != 3 || control != rr && control != rnr && control != rej) {
		return false
	}
	if !l.acknowledge(frame[2] >> 1) {
		return false
	}
	if final && command {
		l.ack, l.final = true, true
	}
	if !isI {
		l.supervisory(control, !command && final)
	}
	if l.va == l.vs && !l.remoteBusy && !l.poll {
		l.deadline = 0
	}
	if !isI {
		return false
	}
	return l.receiveI(control>>1, frame[3:])
}

// N(R) cumulatively acknowledges all I frames up to but excluding nr.
// Ignore numbers outside our outstanding window, including across wrap.
func (l *Link) acknowledge(nr byte) bool {
	advance := (nr - l.va) & 127
	if advance > (l.vs-l.va)&127 {
		return false
	}
	if advance != 0 {
		if l.replaying && (l.resend-l.va)&127 < advance {
			l.resend = nr
		}
		l.head = (l.head + int(advance)) % window
		l.va = nr
		l.headRetries = 0
		if l.va == l.vs {
			l.replaying = false
		}
		l.retries = 0
		l.arm()
	}
	return true
}

func (l *Link) supervisory(control byte, final bool) {
	wasBusy := l.remoteBusy
	l.remoteBusy = control == rnr
	if final && l.poll || control == rej || wasBusy && !l.remoteBusy {
		if final {
			l.poll = false
		}
		l.resend, l.replaying = l.va, l.va != l.vs
		l.retries = 0
		l.arm()
	}
	if l.remoteBusy && l.deadline == 0 {
		l.arm()
	}
}

func (l *Link) receiveI(seq byte, payload []byte) bool {
	l.ack = true
	if len(l.unread) != 0 {
		l.localBusy = true
		return false
	}
	if seq != l.vr {
		// One REJ exception per gap. More frames from the old window
		// may already be in flight; do not restart replay for each one.
		if !l.rejected {
			l.reject, l.rejected = true, true
		}
		return false
	}
	l.reject, l.rejected = false, false
	if l.stats.RxCompression {
		p, err := l.decoder.Decode(l.decoded[:0], payload)
		if err != nil {
			l.err = err
			return false
		}
		l.unread = p
	} else {
		l.unread = append(l.decoded[:0], payload...)
	}
	l.stats.RxFrames++
	l.stats.RxOctets += uint64(len(payload))
	l.vr = (l.vr + 1) & 127
	return len(l.unread) > 0
}

func (l *Link) receiveU(control byte, command bool, data []byte) {
	bit := control & pf
	switch control &^ pf {
	case xid:
		if l.state == active || command == l.caller || !command && l.state != negotiate {
			return
		}
		p, ok := parseXID(data)
		if !ok {
			l.err = ErrProtocol
			return
		}
		if !l.compression {
			p.directions = 0
		}
		l.params = p
		l.retries = 0
		if command {
			l.reply, l.replyPF = xid, bit
			l.arm()
		} else {
			l.state = establish
			l.deadline = l.clock
		}
	case sabme:
		if !command || l.caller || len(data) != 0 {
			return
		}
		if l.state != active {
			l.established()
		} else if l.stats.RxFrames != 0 {
			// A mid-stream reset cannot safely preserve unacknowledged bytes.
			l.err = ErrProtocol
			return
		}
		l.reply, l.replyPF = ua, bit
	case ua:
		if !command && l.state == establish && bit != 0 && len(data) == 0 {
			l.established()
		}
	case disc:
		if command {
			l.reply, l.replyPF, l.state = ua, bit, closing
		}
	case dm:
		if !command {
			l.err = ErrClosed
		}
	}
}

func (l *Link) established() {
	l.state, l.deadline, l.retries = active, 0, 0
	tx, rx := byte(1), byte(2)
	if !l.caller {
		tx, rx = rx, tx
	}
	p := l.params
	l.stats.TxCompression = p.directions&tx != 0
	l.stats.RxCompression = p.directions&rx != 0
	if l.stats.TxCompression {
		l.encoder.Reset(p.codes, p.length)
	}
	if l.stats.RxCompression {
		l.decoder.Reset(p.codes, p.length)
	}
}
