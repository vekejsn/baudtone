package sip

import (
	"context"
	"net"
	"slices"

	bt "baudtone"
	"baudtone/dtmf"
	"baudtone/stream"
)

// ToneCall runs full-duplex audio without training a modem. In-band keys
// and negotiated RTP telephone events have independent receive queues.
type ToneCall struct {
	a    *audio
	keys chan byte
	play chan playback
}

type playback struct {
	ctx  context.Context
	fill func([]int16) int
	done chan struct{}
}

// DialTones sets up a tone call. The context controls setup only.
func (p *Phone) DialTones(ctx context.Context, uri string) (*ToneCall, error) {
	a, err := p.dial(ctx, uri, false)
	if err != nil {
		return nil, err
	}
	return p.startTones(a)
}

// AnswerTones answers immediately without waiting for carrier.
func (i *Incoming) AnswerTones(ctx context.Context) (*ToneCall, error) {
	if err := i.pickup(ctx, i.audioCodecs()); err != nil {
		return nil, err
	}
	return i.phone.startTones(i.audio)
}

func (p *Phone) startTones(a *audio) (*ToneCall, error) {
	if err := a.open(p); err != nil {
		a.Close()
		return nil, err
	}
	d, err := dtmf.NewDetector(a.SampleRate())
	if err != nil {
		a.Close()
		return nil, err
	}
	c := &ToneCall{a: a, keys: make(chan byte, 256), play: make(chan playback)}
	a.watch(p)
	go c.listen(d)
	go c.transmit()
	return c, nil
}

// Done closes when the media session ends.
func (c *ToneCall) Done() <-chan struct{} { return c.a.closed }

// Close stops playback and ends the call.
func (c *ToneCall) Close() error { return c.a.Close() }

// AudioCodec reports the negotiated RTP encoding name.
func (c *ToneCall) AudioCodec() string { return c.a.AudioCodec() }

// RTPStats returns audio packet statistics, excluding telephone events.
func (c *ToneCall) RTPStats() stream.RTPStats { return c.a.RTPStats() }

// Renegotiate requests a new RTP codec and waits for the SIP response.
func (c *ToneCall) Renegotiate(ctx context.Context, codec string) error {
	return c.a.Renegotiate(ctx, codec)
}

// ReadDTMF receives an RTP telephone event, or ErrMode if not negotiated.
func (c *ToneCall) ReadDTMF(ctx context.Context) (byte, error) {
	return c.a.ReadDTMF(ctx)
}

// SendDTMF sends RTP telephone events, or ErrMode if not negotiated.
func (c *ToneCall) SendDTMF(ctx context.Context, keys string) error {
	return c.a.SendDTMF(ctx, keys)
}

// ReadTone receives one in-band DTMF digit, including A-D.
func (c *ToneCall) ReadTone(ctx context.Context) (byte, error) {
	select {
	case <-ctx.Done():
		return 0, ctx.Err()
	case key, ok := <-c.keys:
		if !ok {
			return 0, net.ErrClosed
		}
		return key, nil
	}
}

func (c *ToneCall) listen(d *dtmf.Detector) {
	defer c.Close()
	defer close(c.keys)
	var pcm [160]int16
	var keys [2]byte
	for c.a.ReadPCM(c.a.dialog.Context(), pcm[:]) == nil {
		for _, k := range d.Detect(keys[:0], pcm[:]) {
			select {
			case c.keys <- k:
			default:
				// Never silently omit a digit from a report.
				return
			}
		}
	}
}

// SendTones plays in-band DTMF at 8 kHz, including the final key's gap.
func (c *ToneCall) SendTones(ctx context.Context, keys string, cfg dtmf.Config) error {
	if len(keys) == 0 || (cfg.SampleRate != 0 && cfg.SampleRate != c.a.SampleRate()) {
		return bt.ErrConfig
	}
	gen, err := dtmf.NewGenerator(cfg)
	if err != nil {
		return err
	}
	if err := gen.Queue(keys); err != nil {
		return err
	}
	return c.enqueue(ctx, gen.Generate)
}

// PlayPCM sends signed mono 8 kHz PCM, e.g. an acknowledgement tone.
// The last packet is padded with silence.
func (c *ToneCall) PlayPCM(ctx context.Context, samples []int16) error {
	// Cancellation may return to the caller while a packet is being filled.
	pcm := slices.Clone(samples)
	return c.enqueue(ctx, func(dst []int16) int {
		n := copy(dst, pcm)
		pcm = pcm[n:]
		clear(dst[n:])
		return n
	})
}

func (c *ToneCall) enqueue(ctx context.Context, fill func([]int16) int) error {
	r := playback{ctx, fill, make(chan struct{})}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.Done():
		return net.ErrClosed
	case c.play <- r:
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.Done():
		return net.ErrClosed
	case <-r.done:
		return ctx.Err()
	}
}

func (c *ToneCall) transmit() {
	defer c.Close()
	var pcm [160]int16
	var r playback
	for {
		if r.fill == nil {
			select {
			case <-c.Done():
				return
			case r = <-c.play:
			default:
			}
		}
		// Continue the RTP clock during silence, including for telephone events.
		clear(pcm[:])
		n := 0
		if r.fill != nil && r.ctx.Err() == nil {
			n = r.fill(pcm[:])
		}
		if r.fill != nil && n == 0 {
			close(r.done)
			r = playback{}
		}
		if err := c.a.WritePCM(c.a.dialog.Context(), pcm[:]); err != nil {
			return
		}
		if r.fill != nil && n < len(pcm) {
			close(r.done)
			r = playback{}
		}
	}
}
