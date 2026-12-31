package sip

import (
	"context"
	"io"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/emiago/diago/media"
	"github.com/emiago/diago/media/sdp"

	bt "baudtone"
)

// Inspect the offer while the call is ringing. Diago does the actual SDP
// negotiation when we answer, restricted to the requested media path.
func offeredCodecs(body []byte) []media.Codec {
	sd := sdp.SessionDescription{}
	if sdp.Unmarshal(body, &sd) != nil {
		return nil
	}
	md, err := sd.MediaDescription("audio")
	if err != nil || md.Port <= 0 || md.Port > 65535 || md.Proto != "RTP/AVP" {
		return nil
	}
	attrs := sd.Values("a")
	// Diago emits one entry per matching rtpmap. Decline ambiguous mappings.
	seen := make(map[string]bool)
	for _, a := range attrs {
		if strings.HasPrefix(a, "rtpmap:") {
			pt, _, _ := strings.Cut(a, " ")
			if seen[pt] {
				return nil
			}
			seen[pt] = true
		}
	}
	codecs := make([]media.Codec, len(md.Formats))
	n, _ := media.CodecsFromSDPRead(md.Formats, attrs, codecs)
	return codecs[:n]
}

func (i *Incoming) audioCodecs() []media.Codec {
	codecs := i.phone.cfg.audioCodecs()
	if !slices.Contains(i.offered, codecs[0]) {
		return nil
	}
	if event, ok := telephoneCodec(i.offered); ok {
		codecs[1] = event
		return codecs
	}
	return codecs[:1]
}

func clearCodec(pt byte) media.Codec {
	return media.Codec{Name: "CLEARMODE", PayloadType: pt, SampleRate: 8000, NumChannels: 1, SampleDur: 20 * time.Millisecond}
}

func (i *Incoming) clearCodecs() []media.Codec {
	for _, c := range i.offered {
		// Diago v0.32.2 always emits Opus and telephone-event SDP for
		// 96 and 101 respectively, regardless of the codec name.
		if c.PayloadType < 97 || c.PayloadType > 127 || c.PayloadType == 101 {
			continue
		}
		if strings.EqualFold(c.Name, "CLEARMODE") && c.SampleRate == 8000 && c.NumChannels == 1 {
			return []media.Codec{c}
		}
	}
	return nil
}

// OffersClearMode reports whether this call offers a supported RFC 4040 bearer.
func (i *Incoming) OffersClearMode() bool { return len(i.clearCodecs()) != 0 }

// ClearCall carries 64 kbit/s octets, without G.711, modem training, DTMF
// or HDLC processing. Run one reader and one writer; Close unblocks reads.
type ClearCall struct{ a *audio }

// DialClearMode offers only CLEARMODE/8000 (dynamic payload type 97).
func (p *Phone) DialClearMode(ctx context.Context, uri string) (*ClearCall, error) {
	a, err := p.dial(ctx, uri, true)
	if err != nil {
		return nil, err
	}
	return p.startClear(a)
}

// AnswerClearMode accepts a transparent bearer or rejects the call with 488.
func (i *Incoming) AnswerClearMode(ctx context.Context) (*ClearCall, error) {
	if err := i.pickup(ctx, i.clearCodecs()); err != nil {
		return nil, err
	}
	return i.phone.startClear(i.audio)
}

func (p *Phone) startClear(a *audio) (*ClearCall, error) {
	if err := a.openRTP(); err != nil {
		a.Close()
		return nil, err
	}
	if !strings.EqualFold(a.props.Codec.Name, "CLEARMODE") {
		a.Close()
		return nil, bt.ErrMode
	}
	a.watch(p)
	return &ClearCall{a}, nil
}

func (c *ClearCall) Close() error          { return c.a.Close() }
func (c *ClearCall) Done() <-chan struct{} { return c.a.closed }

// ClearPacket preserves RTP continuity information for the bearer decoder.
// Payload is valid until the next ReadPacket call.
type ClearPacket struct {
	Sequence        uint16
	Timestamp, SSRC uint32
	Payload         []byte
}

// ReadPacket returns the next negotiated payload, without filling gaps or
// reordering packets. A discontinuity can require HDLC resynchronization.
func (c *ClearCall) ReadPacket() (ClearPacket, error) {
	a := c.a
	for {
		n, err := a.reader.Read(a.rx)
		if err != nil {
			return ClearPacket{}, err
		}
		h := a.dialog.Media().RTPPacketReader.PacketHeader
		if n > 0 && h.PayloadType == a.props.Codec.PayloadType {
			return ClearPacket{h.SequenceNumber, h.Timestamp, h.SSRC, a.rx[:n]}, nil
		}
	}
}

// WritePacket sends one paced 20 ms packet. Supply idle octets between frames.
func (c *ClearCall) WritePacket(payload []byte) error {
	if len(payload) != 160 {
		return bt.ErrConfig
	}
	select {
	case <-c.Done():
		return net.ErrClosed
	default:
	}
	n, err := c.a.writer.Write(payload)
	if err == nil && n != len(payload) {
		return io.ErrShortWrite
	}
	return err
}
