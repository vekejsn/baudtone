package sip_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/emiago/sipgo"
	wire "github.com/emiago/sipgo/sip"

	"baudtone/sip"
)

func TestRegisterOutage(t *testing.T) {
	addr, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer addr.Close()
	ua, err := sipgo.NewUA()
	if err != nil {
		t.Fatal(err)
	}
	defer ua.Close()
	srv, err := sipgo.NewServer(ua)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	srv.OnRegister(func(req *wire.Request, tx wire.ServerTransaction) {
		if err := tx.Respond(wire.NewResponseFromRequest(req, 200, "OK", nil)); err != nil {
			t.Error(err)
		}
	})
	// Simulate a blackholed keepalive while REGISTER still works.
	srv.OnOptions(func(_ *wire.Request, tx wire.ServerTransaction) { <-tx.Done() })
	go srv.ServeUDP(addr)
	p, _ := endpoint(t)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	uri := "sip:modem@" + addr.LocalAddr().String()
	r, err := p.Register(ctx, uri, sip.RegisterOptions{Expiry: 4 * time.Second, KeepAlive: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-r.Done():
		if err := r.Close(); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("outage: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("registration did not report outage")
	}
	r, err = p.Register(ctx, uri, sip.RegisterOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRegister(t *testing.T) {
	addr, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer addr.Close()
	ua, err := sipgo.NewUA()
	if err != nil {
		t.Fatal(err)
	}
	defer ua.Close()
	srv, err := sipgo.NewServer(ua)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	p, err := sip.New(sip.Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	type observation struct {
		method          wire.RequestMethod
		callID, expires string
		seq             uint32
		source          string
	}
	seen := make(chan observation, 16)
	handle := func(req *wire.Request, tx wire.ServerTransaction) {
		res := wire.NewResponseFromRequest(req, 200, "OK", nil)
		o := observation{method: req.Method, callID: req.CallID().Value(), seq: req.CSeq().SeqNo, source: req.Source()}
		if req.Method == wire.REGISTER {
			if req.Recipient.User != "" || req.To().Address.User != "modem" || req.Contact() == nil || req.Source() != fmt.Sprintf("127.0.0.1:%d", req.Contact().Address.Port) {
				t.Errorf("invalid registration: %v", req)
			}
			if req.GetHeader("Authorization") == nil {
				challenge := wire.NewResponseFromRequest(req, 401, "Unauthorized", nil)
				challenge.AppendHeader(wire.NewHeader("WWW-Authenticate", `Digest realm="local", nonce="test", algorithm=MD5`))
				if err := tx.Respond(challenge); err != nil {
					t.Error(err)
				}
				return
			}
			o.expires = req.GetHeader("Expires").Value()
			// Give the client a shorter lifetime than requested.
			contact := req.Contact().Clone()
			contact.Params.Add("expires", "2")
			res.AppendHeader(contact)
		}
		seen <- o
		if err := tx.Respond(res); err != nil {
			t.Error(err)
		}
	}
	srv.OnRegister(handle)
	srv.OnOptions(handle)
	go srv.ServeUDP(addr)
	r, err := p.Register(ctx, "sip:modem@"+addr.LocalAddr().String(), sip.RegisterOptions{KeepAlive: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	var first observation
	var ping, refresh bool
	for !ping || !refresh {
		select {
		case o := <-seen:
			if o.method == wire.OPTIONS {
				if o.source != first.source {
					t.Fatalf("OPTIONS source %s, expected %s", o.source, first.source)
				}
				ping = true
			} else if first.callID == "" {
				first = o
			} else {
				if o.callID != first.callID || o.seq <= first.seq || o.expires != "3600" {
					t.Fatal(o)
				}
				refresh = true
			}
		case <-ctx.Done():
			t.Fatal("no refresh or keepalive")
		case <-r.Done():
			t.Fatal(r.Close())
		}
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case o := <-seen:
		if o.callID != first.callID || o.expires != "0" {
			t.Fatal(o)
		}
	case <-ctx.Done():
		t.Fatal("phone close did not unregister")
	}
}
