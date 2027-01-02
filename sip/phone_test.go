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
	return endpointWith(t, sip.Config{})
}

func endpointWith(t *testing.T, cfg sip.Config) (*sip.Phone, int) {
	t.Helper()
	l, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.LocalAddr().(*net.UDPAddr).Port
	l.Close()
	cfg.BindPort = port
	p, err := sip.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	return p, port
}

func TestLocalCall(t *testing.T) {
	for _, s := range []bt.Standard{bt.V21, bt.V22, bt.Bell212A, bt.V22bis} {
		t.Run(s.String(), func(t *testing.T) {
			localCall(t, s, sip.Config{}, sip.Config{}, "PCMA")
		})
	}
}

func TestCodecNegotiation(t *testing.T) {
	for _, tc := range []struct {
		caller, answer []string
		want           string
	}{
		{nil, []string{"pcmu"}, "PCMU"},
		{[]string{"pcmu", "pcma"}, nil, "PCMA"},
		{[]string{"pcma", "g726-40"}, []string{"G726-40", "PCMA"}, "G726-40"},
		{[]string{"g722-64"}, []string{"pcmu", "g722"}, "G722"},
		{[]string{"pcma", "l16"}, []string{"L16", "PCMA"}, "L16"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			localCall(t, bt.V22bis, sip.Config{Codecs: tc.caller}, sip.Config{Codecs: tc.answer}, tc.want)
		})
	}
}

func TestModemToneSwitch(t *testing.T) {
	if testing.Short() {
		t.Skip("real-time V.32bis call")
	}
	cfg := sip.Config{Codecs: []string{"G726-40", "PCMA"}, AutoG711: true, JitterBuffer: 60 * time.Millisecond}
	// Both prefer ADPCM at setup. The caller must recognize the 2100 Hz
	// answering tone and switch the live dialog before the TRN exchange.
	if changes := localCall(t, bt.V32bis, cfg, cfg, "PCMA"); changes != 1 {
		t.Fatalf("G.726: got %d codec changes, want 1", changes)
	}
	// With linear PCM there's no ADPCM distortion to avoid.
	cfg.Codecs = []string{"L16", "PCMA"}
	if changes := localCall(t, bt.V32bis, cfg, cfg, "L16"); changes != 0 {
		t.Fatalf("L16: got %d codec changes, want 0", changes)
	}
}

func localCall(t *testing.T, s bt.Standard, from, to sip.Config, want string) uint64 {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	caller, _ := endpointWith(t, from)
	server, port := endpointWith(t, to)
	cfg := bt.Config{Standard: s}
	if s == bt.V32bis {
		cfg.Training.AutoRetrain = true
		cfg.Link = bt.V42bis
	}
	results := make(chan error, 1)
	go func() {
		c, err := server.Accept(ctx, cfg)
		if err != nil {
			results <- err
			return
		}
		defer c.Close()
		if c.AudioCodec() != want {
			results <- fmt.Errorf("answerer codec %s, want %s", c.AudioCodec(), want)
			return
		}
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
	if c.AudioCodec() != want {
		t.Fatalf("caller codec %s, want %s", c.AudioCodec(), want)
	}
	if s == bt.V32bis && c.Stats().TxBitRate != 14400 {
		t.Fatal(c.RTPStats(), c.Stats())
	}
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
	return c.RTPStats().CodecChanges
}
