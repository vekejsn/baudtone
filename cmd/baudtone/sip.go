package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"baudtone/sip"
)

type sipFlags struct {
	bind, codec, username, register string
	jitter, keepAlive               time.Duration
	autoG711                        bool
}

func addSIPFlags(fs *flag.FlagSet, bind string, fax bool) *sipFlags {
	f := new(sipFlags)
	fs.StringVar(&f.bind, "bind", bind, "local SIP UDP address (IP:port)")
	help := "ordered SIP codecs: pcma, pcmu"
	if !fax {
		help += ", l16, g726-16/24/32/40, g722 (comma-separated)"
		fs.BoolVar(&f.autoG711, "auto-g711", false, "request G.711 when an incoming modem or fax tone is detected")
	}
	fs.DurationVar(&f.jitter, "jitter-buffer", 0, "RTP playout delay and clock recovery, e.g. 40ms (maximum 200ms)")
	fs.StringVar(&f.register, "register", "", "register a SIP address, e.g. sip:modem@pbx.example")
	fs.DurationVar(&f.keepAlive, "keepalive", 0, "send SIP OPTIONS to the registrar at this interval")
	fs.StringVar(&f.codec, "codec", "pcma,pcmu", help)
	fs.StringVar(&f.username, "username", "", "outgoing digest username (password: BAUDTONE_SIP_PASSWORD)")
	return f
}

func (f *sipFlags) g711Only() bool {
	for _, name := range strings.Split(f.codec, ",") {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case "pcma", "pcmu":
		default:
			return false
		}
	}
	return true
}

func (f *sipFlags) open(ctx context.Context) (*sip.Phone, error) {
	if f.register == "" && f.keepAlive != 0 {
		return nil, errors.New("--keepalive requires --register")
	}
	host, port, err := net.SplitHostPort(f.bind)
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(port)
	if err != nil {
		return nil, err
	}
	p, err := sip.New(sip.Config{
		BindHost: host, BindPort: n, Codecs: strings.Split(f.codec, ","),
		Username: f.username, Password: os.Getenv("BAUDTONE_SIP_PASSWORD"),
		JitterBuffer: f.jitter, AutoG711: f.autoG711,
	})
	if err != nil || f.register == "" {
		return p, err
	}
	r, err := f.registerPhone(ctx, p)
	if err != nil {
		p.Close()
		return nil, err
	}
	go f.keepRegistered(ctx, p, r)
	return p, nil
}

func (f *sipFlags) registerPhone(ctx context.Context, p *sip.Phone) (*sip.Registration, error) {
	setup, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return p.Register(setup, f.register, sip.RegisterOptions{KeepAlive: f.keepAlive})
}

// Keep the same signaling socket and active calls during a PBX outage.
// The initial registration must succeed before the command reports readiness.
func (f *sipFlags) keepRegistered(ctx context.Context, p *sip.Phone, r *sip.Registration) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.Done():
		}
		err := r.Close()
		if err == nil {
			return
		}
		for delay := time.Second; ; delay = min(2*delay, 30*time.Second) {
			fmt.Fprintf(os.Stderr, "SIP registration: %v; retrying in %v\n", err, delay)
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			r, err = f.registerPhone(ctx, p)
			if err == nil {
				fmt.Fprintln(os.Stderr, "SIP registration restored")
				break
			}
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
		}
	}
}
