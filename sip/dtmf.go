package sip

import (
	"context"
	"encoding/binary"
	"net"
	"strings"

	"github.com/emiago/diago/media"

	bt "baudtone"
)

const eventKeys = "0123456789*#ABCD"
const maxDigits = 256

// On incoming calls use the peer's dynamic mapping. Diago reserves PT 96
// for Opus when it writes the SDP answer.
func telephoneCodec(codecs []media.Codec) (media.Codec, bool) {
	for _, c := range codecs {
		if c.PayloadType > 96 && c.PayloadType <= 127 && c.Name == "telephone-event" &&
			c.SampleRate == 8000 && c.NumChannels == 1 {
			return c, true
		}
	}
	return media.Codec{}, false
}

type digitRequest struct {
	ctx  context.Context
	keys string
	done chan error
}

type telephoneEvents struct {
	pt  byte
	in  chan byte
	out chan digitRequest
	// Only the RTP writer touches the current request and the event clock.
	current   digitRequest
	tickIndex int
	payload   [4]byte
	// Only the RTP reader touches the duplicate suppression history.
	recent [8]eventID
	next   int
}

type eventID struct {
	ssrc, timestamp uint32
	key             byte
}

func newTelephoneEvents(pt byte) *telephoneEvents {
	return &telephoneEvents{pt: pt, in: make(chan byte, maxDigits), out: make(chan digitRequest)}
}

func (a *audio) SendDTMF(ctx context.Context, keys string) error {
	if a.events == nil {
		return bt.ErrMode
	}
	if len(keys) == 0 || len(keys) > maxDigits {
		return bt.ErrConfig
	}
	keys = strings.ToUpper(keys)
	for i := range keys {
		if strings.IndexByte(eventKeys, keys[i]) < 0 {
			return bt.ErrConfig
		}
	}
	r := digitRequest{ctx: ctx, keys: keys, done: make(chan error, 1)}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-a.closed:
		return net.ErrClosed
	case a.events.out <- r:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-a.closed:
		return net.ErrClosed
	case err := <-r.done:
		return err
	}
}

func (a *audio) ReadDTMF(ctx context.Context) (byte, error) {
	if a.events == nil {
		return 0, bt.ErrMode
	}
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case <-a.closed:
		return 0, net.ErrClosed
	case b := <-a.events.in:
		return b, nil
	}
}

// tick runs just before the regular 20 ms G.711 packet. Interleave event
// packets on the same SSRC and sequence counter without pausing the carrier.
func (e *telephoneEvents) tick(w *media.RTPPacketWriter) error {
	if len(e.current.keys) == 0 {
		select {
		case e.current = <-e.out:
		default:
			return nil
		}
	}
	r := &e.current
	if e.tickIndex == 0 && r.ctx.Err() != nil {
		*r = digitRequest{}
		return nil
	}
	i := e.tickIndex
	if i < 7 {
		e.payload[0] = byte(strings.IndexByte(eventKeys, r.keys[0]))
		e.payload[1] = 10
		// 100 ms tone followed by two redundant copies of the end packet.
		if i >= 4 {
			e.payload[1] |= 0x80
		}
		binary.BigEndian.PutUint16(e.payload[2:], uint16(min(i+1, 5)*160))
		// All packets for one digit carry its onset timestamp. Rewind
		// modulo 2^32 and restore the audio timestamp in the same write.
		offset := uint32(i * 160)
		w.DelayTimestamp(-offset)
		if _, err := w.WriteSamples(e.payload[:], offset, i == 0, e.pt); err != nil {
			r.done <- err
			return err
		}
	}
	e.tickIndex++
	if e.tickIndex == 9 {
		e.tickIndex = 0
		r.keys = r.keys[1:]
		if len(r.keys) == 0 {
			r.done <- nil
			*r = digitRequest{}
		}
	}
	return nil
}

func (e *telephoneEvents) receive(ssrc, ts uint32, p []byte) {
	if len(p) < 4 || p[1]&0x80 == 0 || p[0] >= 16 || binary.BigEndian.Uint16(p[2:]) == 0 {
		return
	}
	id := eventID{ssrc, ts, eventKeys[p[0]]}
	for _, seen := range e.recent {
		if seen == id {
			return
		}
	}
	e.recent[e.next] = id
	e.next = (e.next + 1) % len(e.recent)
	// A stalled event consumer must not stall the modem audio pump.
	select {
	case e.in <- id.key:
	default:
	}
}
