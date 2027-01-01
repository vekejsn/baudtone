package sip

import (
	"context"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/emiago/sipgo"
	wire "github.com/emiago/sipgo/sip"

	bt "baudtone"
)

// RegisterOptions controls the requested contact lifetime and NAT keepalives.
type RegisterOptions struct {
	Expiry    time.Duration // requested lifetime, default one hour
	KeepAlive time.Duration // periodic OPTIONS; zero disables
}

// Registration owns a single Contact binding. Close removes that binding
// without unregistering other devices using the same address of record.
type Registration struct {
	phone   *Phone
	client  *sipgo.Client
	request *wire.Request
	opts    RegisterOptions
	cancel  context.CancelFunc
	done    chan struct{}
	err     error
}

// Done closes when the refresh loop stops. Call Close to get its final error.
func (r *Registration) Done() <-chan struct{} { return r.done }

// Close stops refreshes, unregisters the contact and reports any terminal error.
func (r *Registration) Close() error {
	r.cancel()
	<-r.done
	return r.err
}

// Register waits for the initial REGISTER. Refreshes and optional keepalives
// run until Close or an error. Read the terminal error with Close after Done.
func (p *Phone) Register(ctx context.Context, uri string, opts RegisterOptions) (*Registration, error) {
	target, err := p.target(uri)
	if err != nil {
		return nil, err
	}
	if opts.Expiry == 0 {
		opts.Expiry = time.Hour
	}
	if target.User == "" {
		target.User = p.cfg.Username
	}
	transport, _ := target.UriParams.Get("transport")
	if target.Scheme != "sip" || target.User == "" || target.Host == "" || target.Password != "" ||
		(transport != "" && !strings.EqualFold(transport, "udp")) || net.ParseIP(p.cfg.BindHost).IsUnspecified() ||
		opts.Expiry < time.Second || opts.Expiry > 24*time.Hour || opts.Expiry%time.Second != 0 ||
		opts.KeepAlive < 0 || (opts.KeepAlive > 0 && opts.KeepAlive < time.Second) {
		return nil, bt.ErrConfig
	}
	addr := p.listener.LocalAddr().String()
	client, err := sipgo.NewClient(p.ua, sipgo.WithClientAddr(addr), sipgo.WithClientConnectionAddr(addr), sipgo.WithClientNAT())
	if err != nil {
		return nil, err
	}
	aor := wire.Uri{Scheme: "sip", User: target.User, Host: target.Host}
	from := wire.FromHeader{Address: aor}
	from.Params.Add("tag", wire.GenerateTagN(16))
	target.User = ""
	req := wire.NewRequest(wire.REGISTER, target)
	req.AppendHeader(&from)
	req.AppendHeader(&wire.ToHeader{Address: aor})
	req.AppendHeader(&wire.ContactHeader{Address: wire.Uri{Scheme: "sip", User: aor.User, Host: p.cfg.BindHost, Port: p.cfg.BindPort}})
	run, cancel := context.WithCancel(p.ctx)
	r := &Registration{phone: p, client: client, request: req, opts: opts, cancel: cancel, done: make(chan struct{})}
	p.regMu.Lock()
	if p.closing || p.reg != nil {
		p.regMu.Unlock()
		cancel()
		client.Close()
		return nil, bt.ErrMode
	}
	p.reg = r
	p.regMu.Unlock()
	setup, stop := context.WithCancel(ctx)
	unhook := context.AfterFunc(run, stop)
	ttl, err := r.register(setup, opts.Expiry)
	unhook()
	stop()
	if err != nil {
		r.finish(err)
		return nil, err
	}
	go r.maintain(run, ttl)
	return r, nil
}

func (r *Registration) finish(err error) {
	r.cancel()
	r.client.Close()
	r.phone.regMu.Lock()
	r.phone.reg = nil
	r.err = err
	close(r.done)
	r.phone.regMu.Unlock()
}

func (r *Registration) register(ctx context.Context, expiry time.Duration) (time.Duration, error) {
	req := r.request.Clone()
	req.RemoveHeader("Via")
	req.RemoveHeader("Authorization")
	req.RemoveHeader("Proxy-Authorization")
	req.RemoveHeader("Expires")
	expires := wire.ExpiresHeader(expiry / time.Second)
	req.AppendHeader(&expires)
	// Even a timed-out refresh consumed a CSeq. The release must follow it.
	r.request = req
	res, err := r.client.Do(ctx, req, sipgo.ClientRequestRegisterBuild)
	if err != nil {
		return 0, err
	}
	if res.StatusCode == 401 || res.StatusCode == 407 {
		user := r.phone.cfg.Username
		if user == "" {
			user = req.To().Address.User
		}
		res, err = r.client.DoDigestAuth(ctx, req, res, sipgo.DigestAuth{Username: user, Password: r.phone.cfg.Password})
		if err != nil {
			return 0, err
		}
	}
	if !res.IsSuccess() {
		return 0, &sipgo.ErrDialogResponse{Res: res}
	}
	if expiry == 0 {
		return 0, nil
	}
	value := ""
	if h := res.GetHeader("Expires"); h != nil {
		value = h.Value()
	}
	for _, h := range res.GetHeaders("Contact") {
		if contact, ok := h.(*wire.ContactHeader); ok && contact.Address.Addr() == req.Contact().Address.Addr() {
			if v, ok := contact.Params.Get("expires"); ok {
				value = v
			}
		}
	}
	if value != "" {
		n, err := strconv.ParseUint(value, 10, 32)
		if err != nil || n == 0 {
			return 0, errors.New("sip: registrar returned invalid expiry")
		}
		expiry = min(expiry, time.Duration(n)*time.Second)
	}
	return expiry, nil
}

func (r *Registration) maintain(ctx context.Context, ttl time.Duration) {
	refresh := time.NewTimer(ttl * 3 / 4)
	defer refresh.Stop()
	var ping <-chan time.Time
	if r.opts.KeepAlive > 0 {
		t := time.NewTicker(r.opts.KeepAlive)
		defer t.Stop()
		ping = t.C
	}
	var err error
	for err == nil && ctx.Err() == nil {
		select {
		case <-ctx.Done():
		case <-refresh.C:
			ttl, err = r.register(ctx, r.opts.Expiry)
			if err == nil {
				refresh.Reset(ttl * 3 / 4)
			}
		case <-ping:
			probe, cancel := context.WithTimeout(ctx, min(5*time.Second, ttl/4))
			_, err = r.client.Do(probe, wire.NewRequest(wire.OPTIONS, r.request.Recipient))
			cancel()
		}
	}
	if ctx.Err() != nil {
		err = nil
	}
	cleanup, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_, release := r.register(cleanup, 0)
	r.finish(errors.Join(err, release))
}
