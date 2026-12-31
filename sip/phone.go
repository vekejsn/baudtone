// Package sip connects modems, telephone tones and transparent data to SIP/RTP.
package sip

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/emiago/diago"
	"github.com/emiago/diago/media"
	"github.com/emiago/sipgo"
	wire "github.com/emiago/sipgo/sip"

	bt "baudtone"
	"baudtone/codec/g711"
	"baudtone/stream"
)

type Config struct {
	BindHost           string
	BindPort           int
	Username, Password string
	MuLaw              bool // advertise PCMU instead of PCMA
}

type Phone struct {
	cfg      Config
	ua       *sipgo.UserAgent
	stack    *diago.Diago
	incoming chan *Incoming
	ctx      context.Context
	cancel   context.CancelFunc
}

// New starts a UDP endpoint. Use a routable local interface address for BindHost.
func New(c Config) (*Phone, error) {
	if c.BindHost == "" {
		c.BindHost = "127.0.0.1"
	}
	if net.ParseIP(c.BindHost) == nil || c.BindPort < 0 || c.BindPort > 65535 {
		return nil, bt.ErrConfig
	}
	name := c.Username
	if name == "" {
		name = "baudtone"
	}
	ua, err := sipgo.NewUA(sipgo.WithUserAgent(name))
	if err != nil {
		return nil, err
	}
	dg := diago.NewDiago(ua, diago.WithTransport(diago.Transport{Transport: "udp", BindHost: c.BindHost, BindPort: c.BindPort}),
		diago.WithMediaConfig(diago.MediaConfig{Codecs: c.audioCodecs()}))
	ctx, cancel := context.WithCancel(context.Background())
	p := &Phone{cfg: c, ua: ua, stack: dg, incoming: make(chan *Incoming), ctx: ctx, cancel: cancel}
	if err := dg.ServeBackground(ctx, p.offer); err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

func (c Config) audioCodecs() []media.Codec {
	codec := media.CodecAudioAlaw
	if c.MuLaw {
		codec = media.CodecAudioUlaw
	}
	return []media.Codec{codec, media.CodecTelephoneEvent8000}
}

func (p *Phone) Close() error { p.cancel(); return p.ua.Close() }

func (p *Phone) offer(d *diago.DialogServerSession) {
	if err := d.Ringing(); err != nil {
		return
	}
	call := &Incoming{phone: p, dialog: d, audio: newAudio(d), offered: offeredCodecs(d.InviteRequest.Body())}
	select {
	case <-p.ctx.Done():
		return
	case <-d.Context().Done():
		return
	case p.incoming <- call:
	}
	// Diago owns the dialog until this handler returns. A cancelled
	// offer may still be in the application's hands, awaiting ATA.
	select {
	case <-call.audio.closed:
		return
	case <-p.ctx.Done():
	case <-d.Context().Done():
	}
	if !call.claimed.CompareAndSwap(false, true) {
		<-call.audio.closed
	}
}

// Incoming represents a ringing, unanswered SIP call. Answer or Reject it once.
type Incoming struct {
	phone   *Phone
	dialog  *diago.DialogServerSession
	audio   *audio
	offered []media.Codec
	claimed atomic.Bool
}

func (i *Incoming) Done() <-chan struct{} { return i.dialog.Context().Done() }

// Caller and Called return the original From and To URI users. They are
// signaling metadata, not authenticated terminal identities.
func (i *Incoming) Caller() string { return i.dialog.FromUser() }
func (i *Incoming) Called() string { return i.dialog.ToUser() }

// Recipient is the Request-URI user, which can differ from Called after routing.
func (i *Incoming) Recipient() string { return i.dialog.InviteRequest.Recipient.User }

// Reject declines the call with SIP 486 Busy Here.
func (i *Incoming) Reject() error {
	if !i.claimed.CompareAndSwap(false, true) {
		return net.ErrClosed
	}
	defer close(i.audio.closed)
	if i.dialog.Context().Err() != nil {
		return net.ErrClosed
	}
	return i.dialog.Respond(wire.StatusBusyHere, "Busy Here", nil)
}

// WaitRing returns the next call without answering or opening the media path.
func (p *Phone) WaitRing(ctx context.Context) (*Incoming, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.ctx.Done():
		return nil, net.ErrClosed
	case i := <-p.incoming:
		return i, nil
	}
}

// Answer accepts this specific call and waits for modem carrier acquisition.
func (i *Incoming) Answer(ctx context.Context, cfg bt.Config) (*stream.Conn, error) {
	m, err := newModem(cfg, bt.Answer)
	if err != nil {
		i.Reject()
		return nil, err
	}
	return i.answer(ctx, m)
}

func (i *Incoming) answer(ctx context.Context, m bt.Modem) (*stream.Conn, error) {
	if err := i.pickup(ctx, i.audioCodecs()); err != nil {
		m.Close()
		return nil, err
	}
	return i.phone.connect(ctx, i.audio, m)
}

// claim reserves the offer for a single answer. The owner must release
// the incoming handler on failure or hand it off to the established call.
func (i *Incoming) claim(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		i.Reject()
		return err
	}
	if !i.claimed.CompareAndSwap(false, true) {
		return net.ErrClosed
	}
	if i.dialog.Context().Err() != nil || i.phone.ctx.Err() != nil {
		close(i.audio.closed)
		return net.ErrClosed
	}
	return nil
}

func (i *Incoming) decline(code int, reason string, cause error) error {
	defer close(i.audio.closed)
	return errors.Join(cause, i.dialog.Respond(code, reason, nil))
}

func (i *Incoming) pickup(ctx context.Context, codecs []media.Codec) error {
	if err := i.claim(ctx); err != nil {
		return err
	}
	if len(codecs) == 0 {
		return i.decline(488, "Not Acceptable Here", bt.ErrMode)
	}
	if err := i.dialog.AnswerOptions(diago.AnswerOptions{Codecs: codecs}); err != nil {
		close(i.audio.closed)
		return err
	}
	return nil
}

func newModem(cfg bt.Config, role bt.Role) (bt.Modem, error) {
	if cfg.RawBits || (cfg.SampleRate != 0 && cfg.SampleRate != 8000) {
		return nil, bt.ErrConfig
	}
	cfg.Role = role
	cfg.Training.WaitCarrier = true
	return bt.New(cfg)
}

// Dial sends INVITE to a complete sip: URI and waits for modem carrier.
func (p *Phone) Dial(ctx context.Context, uri string, cfg bt.Config) (*stream.Conn, error) {
	m, err := newModem(cfg, bt.Originate)
	if err != nil {
		return nil, err
	}
	a, err := p.dial(ctx, uri, false)
	if err != nil {
		m.Close()
		return nil, err
	}
	return p.connect(ctx, a, m)
}

func (p *Phone) target(uri string) (wire.Uri, error) {
	var target wire.Uri
	if p.ctx.Err() != nil {
		return target, net.ErrClosed
	}
	err := wire.ParseUri(uri, &target)
	return target, err
}

// callContext ends when either the operation or the phone shuts down.
func (p *Phone) callContext(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(p.ctx, cancel)
	return ctx, func() {
		stop()
		cancel()
	}
}

func (p *Phone) dial(ctx context.Context, uri string, clearMode bool) (*audio, error) {
	target, err := p.target(uri)
	if err != nil {
		return nil, err
	}
	d, err := p.invite(ctx, target, clearMode, nil)
	if err != nil {
		return nil, err
	}
	return newAudio(d), nil
}

func (p *Phone) invite(ctx context.Context, target wire.Uri, clearMode bool, imageSDP []byte) (*diago.DialogClientSession, error) {
	ctx, release := p.callContext(ctx)
	defer release()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// SIP CANCEL requires a provisional response. Without one, sipgo
	// normally waits up to 32 seconds for the INVITE transaction to expire.
	// Stop retransmitting immediately on abort, but still cancel ringing calls.
	var provisional atomic.Bool
	setup, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	defer cancel(nil)
	stop := context.AfterFunc(ctx, func() {
		if provisional.Load() {
			cancel(ctx.Err())
		} else {
			cancel(sipgo.WaitAnswerForceCancelErr)
		}
	})
	defer stop()
	d, err := p.stack.NewDialog(target, diago.NewDialogOptions{})
	if err != nil {
		return nil, err
	}
	if clearMode {
		// Limit just this INVITE to transparent data, leaving the endpoint's
		// G.711 defaults intact for concurrent tone and modem calls.
		s, err := media.NewMediaSession(net.ParseIP(p.cfg.BindHost), 0)
		if err != nil {
			d.Close()
			return nil, err
		}
		s.Codecs = []media.Codec{clearCodec(97)}
		d.InitMediaSession(s, nil, nil)
	}
	opts := diago.InviteClientOptions{
		Username: p.cfg.Username, Password: p.cfg.Password,
		OnResponse: func(r *wire.Response) error {
			provisional.Store(r.IsProvisional())
			return nil
		},
	}
	if imageSDP != nil {
		// Diago's audio media builder only accepts RTP. Keep its dialog
		// routing, authentication and lifetime, using sipgo for image SDP.
		cli := d.DialogClientSession
		d.InviteRequest.AppendHeader(&d.UA.ContactHDR)
		d.InviteRequest.AppendHeader(wire.NewHeader("Content-Type", "application/sdp"))
		d.InviteRequest.SetBody(imageSDP)
		err = cli.Invite(setup)
		if err == nil {
			err = cli.WaitAnswer(setup, sipgo.AnswerOptions{Username: opts.Username, Password: opts.Password, OnResponse: opts.OnResponse})
		}
		if err == nil {
			err = cli.Ack(setup)
		}
	} else {
		err = d.Invite(setup, opts)
		if err == nil {
			err = d.Ack(setup)
		}
	}
	if err != nil {
		d.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	return d, nil
}

// Accept answers the next incoming call and waits for modem carrier.
func (p *Phone) Accept(ctx context.Context, cfg bt.Config) (*stream.Conn, error) {
	m, err := newModem(cfg, bt.Answer)
	if err != nil {
		return nil, err
	}
	i, err := p.WaitRing(ctx)
	if err != nil {
		m.Close()
		return nil, err
	}
	return i.answer(ctx, m)
}

func (p *Phone) connect(ctx context.Context, a *audio, m bt.Modem) (*stream.Conn, error) {
	if err := a.open(); err != nil {
		m.Close()
		a.Close()
		return nil, err
	}
	c := stream.New(m, a)
	go func() {
		run, cancel := p.callContext(a.dialog.Context())
		defer cancel()
		c.Run(run)
	}()
	if err := c.WaitCarrier(ctx); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

type audio struct {
	dialog    diago.DialogSession
	closed    chan struct{}
	closeOnce sync.Once
	closeErr  error
	reader    io.Reader
	writer    io.Writer
	props     diago.MediaProps
	encode    func(int16) byte
	decode    func(byte) int16
	rx        []byte
	remaining []byte
	tx        [160]byte
	events    *telephoneEvents
}

func newAudio(d diago.DialogSession) *audio { return &audio{dialog: d, closed: make(chan struct{})} }
func (a *audio) openRTP() error {
	var err error
	a.rx = make([]byte, media.RTPBufSize)
	common := a.dialog.Media().MediaSession().CommonCodecs()
	if _, ok := media.CodecAudioFromList(common); !ok {
		return errors.New("sip: no common audio codec")
	}
	if codec, ok := telephoneCodec(common); ok {
		a.events = newTelephoneEvents(codec.PayloadType)
	}
	a.reader, err = a.dialog.Media().AudioReader(diago.WithAudioReaderMediaProps(&a.props))
	if err != nil {
		return err
	}
	a.writer, err = a.dialog.Media().AudioWriter()
	return err
}

func (a *audio) open() error {
	if err := a.openRTP(); err != nil {
		return err
	}
	switch a.props.Codec.PayloadType {
	case 8:
		a.encode, a.decode = g711.EncodeA, g711.DecodeA
	case 0:
		a.encode, a.decode = g711.EncodeMu, g711.DecodeMu
	default:
		return errors.New("sip: expected PCMA or PCMU")
	}
	return nil
}

// Modem calls are watched by stream.Conn.Run. Other media paths must also
// release blocked RTP reads and the incoming handler on remote hangup.
func (a *audio) watch(p *Phone) {
	go func() {
		select {
		case <-a.closed:
			return
		case <-p.ctx.Done():
		case <-a.dialog.Context().Done():
		}
		a.Close()
	}()
}
func (a *audio) SampleRate() int      { return 8000 }
func (a *audio) LocalAddr() net.Addr  { v, _ := net.ResolveUDPAddr("udp", a.props.Laddr); return v }
func (a *audio) RemoteAddr() net.Addr { v, _ := net.ResolveUDPAddr("udp", a.props.Raddr); return v }
func (a *audio) ReadPCM(ctx context.Context, pcm []int16) error {
	// Preserve packet boundaries until after payload classification. A
	// four-byte telephone event is not four samples of companded audio.
	for len(pcm) > 0 {
		if len(a.remaining) == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
			n, err := a.reader.Read(a.rx[:])
			if err != nil {
				return err
			}
			h := a.dialog.Media().RTPPacketReader.PacketHeader
			if a.events != nil && h.PayloadType == a.events.pt {
				a.events.receive(h.SSRC, h.Timestamp, a.rx[:n])
				continue
			}
			if h.PayloadType != a.props.Codec.PayloadType {
				continue
			}
			a.remaining = a.rx[:n]
		}
		n := min(len(a.remaining), len(pcm))
		for i, x := range a.remaining[:n] {
			pcm[i] = a.decode(x)
		}
		pcm = pcm[n:]
		a.remaining = a.remaining[n:]
	}
	return ctx.Err()
}
func (a *audio) WritePCM(ctx context.Context, pcm []int16) error {
	if len(pcm) != len(a.tx) {
		return bt.ErrConfig
	}
	if a.events != nil {
		if err := a.events.tick(a.dialog.Media().RTPPacketWriter); err != nil {
			return err
		}
	}
	for i, x := range pcm {
		a.tx[i] = a.encode(x)
	}
	n, err := a.writer.Write(a.tx[:])
	if err != nil {
		return err
	}
	if n != len(a.tx) {
		return io.ErrShortWrite
	}
	return ctx.Err()
}
func (a *audio) Close() error {
	a.closeOnce.Do(func() { a.closeErr = a.hangup() })
	return a.closeErr
}

func (a *audio) hangup() error {
	defer close(a.closed)
	var err error
	if a.dialog.Context().Err() == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		err = a.dialog.Hangup(ctx)
	}
	return errors.Join(err, a.dialog.Close())
}
