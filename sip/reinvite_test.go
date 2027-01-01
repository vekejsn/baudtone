package sip_test

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/dtmf"
	"baudtone/sip"
)

func TestReinvite(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	cfg := sip.Config{Codecs: []string{"G726-40", "PCMA", "PCMU"}, JitterBuffer: 40 * time.Millisecond}
	caller, _ := endpointWith(t, cfg)
	cfg.Codecs = cfg.Codecs[:2]
	cfg.AutoG711 = true
	server, port := endpointWith(t, cfg)
	type result struct {
		call *sip.ToneCall
		err  error
	}
	done := make(chan result, 1)
	go func() {
		c, err := caller.DialTones(ctx, fmt.Sprintf("sip:test@127.0.0.1:%d", port))
		done <- result{c, err}
	}()
	ring, err := server.WaitRing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ring.AnswerTones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	r := <-done
	if r.err != nil {
		t.Fatal(r.err)
	}
	a := r.call
	defer a.Close()
	check := func(want string) {
		t.Helper()
		if a.AudioCodec() != want || b.AudioCodec() != want {
			t.Fatalf("want %s, got %s/%s; %+v / %+v", want, a.AudioCodec(), b.AudioCodec(), a.RTPStats(), b.RTPStats())
		}
	}
	check("G726-40")
	if err := a.Renegotiate(ctx, "PCMU"); !errors.Is(err, bt.ErrMode) {
		t.Fatalf("unsupported codec: %v", err)
	}
	check("G726-40")
	if err := a.Renegotiate(ctx, "PCMA"); err != nil {
		t.Fatal(err)
	}
	check("PCMA")
	if err := b.Renegotiate(ctx, "G726-40"); err != nil {
		t.Fatal(err)
	}
	check("G726-40")
	pcm := make([]int16, 4000)
	for i := range pcm {
		pcm[i] = int16(5000 * math.Sin(2*math.Pi*1100*float64(i)/8000))
	}
	if err := a.PlayPCM(ctx, pcm); err != nil {
		t.Fatal(err)
	}
	check("PCMA")
	if err := b.SendTones(ctx, "*", dtmf.Config{}); err != nil {
		t.Fatal(err)
	}
	if key, err := a.ReadTone(ctx); err != nil || key != '*' {
		t.Fatal(key, err)
	}
	if err := a.SendDTMF(ctx, "#"); err != nil {
		t.Fatal(err)
	}
	if key, err := b.ReadDTMF(ctx); err != nil || key != '#' {
		t.Fatal(key, err)
	}
	for _, c := range []*sip.ToneCall{a, b} {
		if s := c.RTPStats(); s.CodecChanges != 3 || s.Sent < 20 || s.Received < 20 || s.SwitchFailures != 0 {
			t.Fatal(s)
		}
	}
}
