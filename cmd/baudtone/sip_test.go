package main

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	"github.com/emiago/sipgo"
	wire "github.com/emiago/sipgo/sip"
)

func TestRegistrationRecoversAfterFailedRefresh(t *testing.T) {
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
	var attempts atomic.Int32
	type binding struct{ source, callID string }
	seen := make(chan binding, 8)
	srv.OnRegister(func(req *wire.Request, tx wire.ServerTransaction) {
		res := wire.NewResponseFromRequest(req, 200, "OK", nil)
		if req.GetHeader("Expires").Value() != "0" {
			// Fail the first renewal, then accept the new binding and its refresh.
			if attempts.Add(1) == 2 {
				res = wire.NewResponseFromRequest(req, 503, "Service Unavailable", nil)
			} else {
				res.AppendHeader(wire.NewHeader("Expires", "1"))
			}
			seen <- binding{req.Source(), req.CallID().Value()}
		}
		if err := tx.Respond(res); err != nil {
			t.Error(err)
		}
	})
	go srv.ServeUDP(addr)
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	flags := sipFlags{bind: "127.0.0.1:0", codec: "pcma", register: "sip:modem@" + addr.LocalAddr().String()}
	p, err := flags.open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	var got [4]binding
	for i := range got {
		select {
		case got[i] = <-seen:
		case <-ctx.Done():
			t.Fatalf("registration stopped after %d requests", i)
		}
	}
	if got[0] != got[1] || got[2] != got[3] || got[0].source != got[2].source || got[0].callID == got[2].callID {
		t.Fatalf("expected a fresh binding on the same socket: %+v", got)
	}
}
