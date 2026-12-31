//go:build linux || darwin || freebsd || netbsd || openbsd

package sipline_test

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/hayes"
	"baudtone/hayes/sipline"
	"baudtone/sip"
)

type client struct {
	t    *testing.T
	f    *os.File
	addr string
}

func endpoint(t *testing.T, server string) *client {
	t.Helper()
	l, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.LocalAddr().(*net.UDPAddr)
	l.Close()
	p, err := sip.New(sip.Config{BindPort: addr.Port})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	terminal, name, err := hayes.OpenPTY()
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(name, os.O_RDWR|syscall.O_NOCTTY|syscall.O_NONBLOCK, 0)
	if err != nil {
		terminal.Close()
		t.Fatal(err)
	}
	cfg := hayes.Config{
		Line:         sipline.Line{Phone: p, Server: server, Modem: bt.Config{Standard: bt.V22bis}},
		RingInterval: 200 * time.Millisecond,
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- hayes.Run(ctx, terminal, cfg) }()
	t.Cleanup(func() {
		cancel()
		defer f.Close()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("shutdown: %v", err)
			}
		case <-time.After(4 * time.Second):
			t.Error("Run did not release PTY")
		}
	})
	c := &client{t: t, f: f, addr: addr.String()}
	c.send("ATE0S12=2\r")
	c.expect("ATE0S12=2\r\r\nOK\r\n")
	return c
}

func (c *client) send(s string) {
	c.t.Helper()
	if _, err := io.WriteString(c.f, s); err != nil {
		c.t.Fatal(err)
	}
}
func (c *client) expect(s string) {
	c.t.Helper()
	if err := c.f.SetReadDeadline(time.Now().Add(6 * time.Second)); err != nil {
		c.t.Fatal(err)
	}
	buf := make([]byte, len(s))
	n, err := io.ReadFull(c.f, buf)
	if err != nil || string(buf) != s {
		c.t.Fatalf("port %s got %q, want %q: %v", c.addr, buf[:n], s, err)
	}
}

func TestManualAnswer(t *testing.T) {
	b := endpoint(t, "")
	a := endpoint(t, b.addr)
	a.send("ATDT1234\r")
	b.expect("\r\nRING\r\n")
	b.send("ATA\r")
	a.expect("\r\nCONNECT 2400\r\n")
	b.expect("\r\nCONNECT 2400\r\n")
	payload := "\n\x00\x01\x03\x11\x13\xff\r\n+++ATH\r" + strings.Repeat("data", 16)
	a.send(payload)
	b.expect(payload)
	b.send("+++")
	b.expect("\r\nOK\r\n")
	a.send("reply")
	b.send("ATO\r")
	b.expect("\r\nCONNECT 2400\r\nreply")
	// ATO starts a fresh guard interval (S12=2, 40 ms).
	time.Sleep(60 * time.Millisecond)
	b.send("+++")
	b.expect("\r\nOK\r\n")
	b.send("ATH\r")
	b.expect("\r\nOK\r\n")
	a.expect("\r\nNO CARRIER\r\n")
	a.send("AT\r")
	a.expect("\r\nOK\r\n")
}

func TestAutoAnswer(t *testing.T) {
	b := endpoint(t, "")
	a := endpoint(t, "")
	b.send("ATS0=2\r")
	b.expect("\r\nOK\r\n")
	a.send("ATDsip:Test@" + b.addr + "\r")
	b.expect("\r\nRING\r\n\r\nRING\r\n")
	a.expect("\r\nCONNECT 2400\r\n")
	b.expect("\r\nCONNECT 2400\r\n")
	b.send("hello")
	a.expect("hello")
}

func TestRejectAndCancel(t *testing.T) {
	b := endpoint(t, "")
	a := endpoint(t, b.addr)
	a.send("ATD123\r")
	b.expect("\r\nRING\r\n")
	b.send("ATH0\r")
	b.expect("\r\nOK\r\n")
	a.expect("\r\nBUSY\r\n")
	a.send("ATD123\r")
	b.expect("\r\nRING\r\n")
	a.send("\r")
	a.expect("\r\nNO CARRIER\r\n")
	b.expect("\r\nNO CARRIER\r\n")
}

func TestSilentDestination(t *testing.T) {
	// A UDP listener that never replies to INVITE. S7 must return control
	// to the terminal, and shutdown must not wait for SIP's transaction timer.
	sink, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sink.Close() })
	a := endpoint(t, sink.LocalAddr().String())
	a.send("ATS7=1D123\r")
	a.expect("\r\nNO ANSWER\r\n")
	a.send("AT\r")
	a.expect("\r\nOK\r\n")
}
