package sip_test

import (
	"context"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/sip"
)

func endpoint(t *testing.T) (*sip.Phone, int) {
	t.Helper()
	l, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.LocalAddr().(*net.UDPAddr).Port
	l.Close()
	p, err := sip.New(sip.Config{BindPort: port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p, port
}

func TestLocalCall(t *testing.T) {
	for _, s := range []bt.Standard{bt.V21, bt.V22, bt.Bell212A, bt.V22bis} {
		t.Run(s.String(), func(t *testing.T) {
			localCall(t, s)
		})
	}
}

func localCall(t *testing.T, s bt.Standard) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	caller, _ := endpoint(t)
	server, port := endpoint(t)
	cfg := bt.Config{Standard: s}
	results := make(chan error, 1)
	go func() {
		c, err := server.Accept(ctx, cfg)
		if err != nil {
			results <- err
			return
		}
		defer c.Close()
		if s == bt.V22bis {
			key, err := c.ReadDTMF(ctx)
			if err != nil || key != '#' {
				results <- fmt.Errorf("telephone event: %q, %v", key, err)
				return
			}
		}
		c.SetDeadline(time.Now().Add(3 * time.Second))
		b := make([]byte, 4)
		if _, err = io.ReadFull(c, b); err == nil {
			_, err = c.Write(b)
		}
		results <- err
		select {
		case <-c.Done():
		case <-ctx.Done():
		}
	}()
	c, err := caller.Dial(ctx, fmt.Sprintf("sip:test@127.0.0.1:%d", port), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.SetDeadline(time.Now().Add(4 * time.Second))
	if s == bt.V22bis {
		if err := c.SendDTMF(ctx, "#"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = c.Write([]byte("test")); err != nil {
		t.Fatal(err)
	}
	if err = <-results; err != nil {
		t.Fatal(err)
	}
	b := make([]byte, 4)
	if _, err = io.ReadFull(c, b); err != nil || string(b) != "test" {
		t.Fatalf("echo %q: %v", b, err)
	}
}
