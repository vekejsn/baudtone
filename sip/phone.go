// Package sip connects modems, telephone tones and transparent data to SIP/RTP.
package sip

import (
	"context"
	"errors"
	"net"
	"sync"
	"time"

	"github.com/emiago/diago"
	"github.com/emiago/diago/media"
	"github.com/emiago/sipgo"
	wire "github.com/emiago/sipgo/sip"

	bt "baudtone"
	"baudtone/stream"
)

// Config sets the UDP signaling address, credentials and RTP preferences.
// The zero value binds an available port on 127.0.0.1 and offers PCMA then PCMU.
type Config struct {
	BindHost           string
	BindPort           int
	Username, Password string
	MuLaw              bool          // prefer PCMU when Codecs is nil
	Codecs             []string      // ordered allowlist; nil offers PCMA and PCMU
	JitterBuffer       time.Duration // 0 disables timed playout, maximum 200 ms
	AutoG711           bool          // request G.711 on incoming fax or modem tones
}

// Phone shares one UDP signaling socket across calls. To train multiple
// callers concurrently, pass each WaitRing result to a separate goroutine
// and call Incoming.Answer there. Close calls before closing their phone.
type Phone struct {
	cfg       Config
	codecs    []media.Codec
	ua        *sipgo.UserAgent
	listener  *net.UDPConn
	stack     *diago.Diago
	incoming  chan *Incoming
	ctx       context.Context
	cancel    context.CancelFunc
	calls     sync.Map // dialog ID -> *audio
	regMu     sync.Mutex
	reg       *Registration
	closing   bool
	closeOnce sync.Once
	closeErr  error
}

// Diago's ServeBackground signals readiness just after bind, before sipgo
// publishes the listener for outbound requests. The first read begins
// after publication, so an immediate REGISTER or INVITE can reuse the port.
type sipListener struct {
	*net.UDPConn
	ready chan struct{}
	once  sync.Once
}

func (l *sipListener) ReadFrom(buf []byte) (int, net.Addr, error) {
	l.once.Do(func() { close(l.ready) })
	return l.UDPConn.ReadFrom(buf)
}

// New starts a UDP endpoint. Use a routable local interface address for BindHost.
func New(c Config) (*Phone, error) {
	if c.BindHost == "" {
		c.BindHost = "127.0.0.1"
	}
	if net.ParseIP(c.BindHost) == nil || c.BindPort < 0 || c.BindPort > 65535 ||
		c.JitterBuffer < 0 || c.JitterBuffer > 200*time.Millisecond {
		return nil, bt.ErrConfig
	}
	codecs, err := c.audioCodecs()
	if err != nil {
		return nil, err
	}
	name := c.Username
	if name == "" {
		name = "baudtone"
	}
	ua, err := sipgo.NewUA(sipgo.WithUserAgent(name))
	if err != nil {
		return nil, err
	}
	server, err := sipgo.NewServer(ua)
	if err != nil {
		ua.Close()
		return nil, err
	}
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.ParseIP(c.BindHost), Port: c.BindPort})
	if err != nil {
		ua.Close()
		return nil, err
	}
	c.BindPort = conn.LocalAddr().(*net.UDPAddr).Port
	ctx, cancel := context.WithCancel(context.Background())
	p := &Phone{cfg: c, codecs: codecs, ua: ua, listener: conn, incoming: make(chan *Incoming), ctx: ctx, cancel: cancel}
	p.stack = diago.NewDiago(ua, diago.WithServer(server),
		diago.WithTransport(diago.Transport{Transport: "udp", BindHost: c.BindHost, BindPort: c.BindPort}),
		diago.WithMediaConfig(diago.MediaConfig{Codecs: codecs}), diago.WithServerRequestMiddleware(p.inDialog))
	p.stack.HandleFunc(p.offer)
	l := &sipListener{UDPConn: conn, ready: make(chan struct{})}
	stopped := make(chan error, 1)
	go func() { stopped <- server.ServeUDP(l) }()
	select {
	case <-l.ready:
		return p, nil
	case err := <-stopped:
		p.Close()
		if err == nil {
			err = net.ErrClosed
		}
		return nil, err
	}
}

// Close unregisters any active contact, cancels setup and releases the listener.
func (p *Phone) Close() error {
	p.closeOnce.Do(func() {
		p.regMu.Lock()
		p.closing = true
		r := p.reg
		p.regMu.Unlock()
		if r != nil {
			p.closeErr = r.Close()
		}
		p.cancel()
		p.closeErr = errors.Join(p.closeErr, p.listener.Close(), p.ua.Close())
	})
	return p.closeErr
}

func (p *Phone) offer(d *diago.DialogServerSession) {
	if err := d.Ringing(); err != nil {
		return
	}
	call := &Incoming{phone: p, dialog: d, audio: newAudio(d), offered: audioSDP(d.InviteRequest)}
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

func newModem(cfg bt.Config, role bt.Role) (bt.Modem, error) {
	if cfg.RawBits || (cfg.SampleRate != 0 && cfg.SampleRate != 8000) {
		return nil, bt.ErrConfig
	}
	cfg.Role = role
	cfg.Training.WaitCarrier = true
	return bt.New(cfg)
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
	if err := a.open(p); err != nil {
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
