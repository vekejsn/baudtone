package sip_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/dtmf"
	"baudtone/sip"
)

func TestSharedEndpoint(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	caller, _ := endpoint(t)
	server, port := endpoint(t)
	uri := func(user string) string { return fmt.Sprintf("sip:%s@127.0.0.1:%d", user, port) }
	// Keep both dialogs open on the same pair of UDP endpoints.
	type result struct {
		call *sip.ClearCall
		err  error
	}
	data := make(chan result, 1)
	go func() {
		c, err := caller.DialClearMode(ctx, uri("7777"))
		data <- result{c, err}
	}()
	ring, err := server.WaitRing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ring.Caller() != "baudtone" || ring.Called() != "7777" || ring.Recipient() != "7777" || !ring.OffersClearMode() {
		t.Fatalf("unexpected offer: %q -> %q (%q), clear=%v", ring.Caller(), ring.Called(), ring.Recipient(), ring.OffersClearMode())
	}
	rx, err := ring.AnswerClearMode(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rx.Close()
	stop := context.AfterFunc(ctx, func() { rx.Close() })
	defer stop()
	out := <-data
	if out.err != nil {
		t.Fatal(out.err)
	}
	tx := out.call
	defer tx.Close()
	if err := ring.Reject(); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("second answer: %v", err)
	}

	type toneResult struct {
		call *sip.ToneCall
		err  error
	}
	voice := make(chan toneResult, 1)
	go func() {
		c, err := caller.DialTones(ctx, uri("5555"))
		voice <- toneResult{c, err}
	}()
	ring, err = server.WaitRing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ring.Called() != "5555" || ring.OffersClearMode() {
		t.Fatal("data offer leaked into tone call")
	}
	b, err := ring.AnswerTones(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	v := <-voice
	if v.err != nil {
		t.Fatal(v.err)
	}
	a := v.call
	defer a.Close()

	if err := tx.WritePacket(make([]byte, 159)); !errors.Is(err, bt.ErrConfig) {
		t.Fatalf("short packet: %v", err)
	}
	var last sip.ClearPacket
	for j := range 3 {
		payload := make([]byte, 160)
		for i := range payload {
			payload[i] = byte(j*160 + i)
		}
		if err := tx.WritePacket(payload); err != nil {
			t.Fatal(err)
		}
		got, err := rx.ReadPacket()
		if err != nil || !bytes.Equal(got.Payload, payload) {
			t.Fatalf("CLEARMODE packet %d: %x, %v", j, got.Payload, err)
		}
		if j > 0 && (got.SSRC != last.SSRC || got.Sequence != last.Sequence+1 || got.Timestamp != last.Timestamp+160) {
			t.Fatal("RTP discontinuity")
		}
		last = got
	}
	if err := a.SendTones(ctx, "AA00BB", dtmf.Config{Tone: 75 * time.Millisecond, Gap: 85 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []byte("AA00BB") {
		if key, err := b.ReadTone(ctx); err != nil || key != want {
			t.Fatalf("in-band: got %q, want %q (%v)", key, want, err)
		}
	}
	if err := b.SendDTMF(ctx, "DD"); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if key, err := a.ReadDTMF(ctx); err != nil || key != 'D' {
			t.Fatalf("telephone event: %q, %v", key, err)
		}
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-b.Done():
	case <-ctx.Done():
		t.Fatal("remote hangup did not release tone call")
	}
	if err := tx.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := rx.ReadPacket(); err == nil || ctx.Err() != nil {
		t.Fatalf("remote hangup did not interrupt RTP: %v", err)
	}
}

func TestNoVoiceFallback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	caller, _ := endpoint(t)
	server, port := endpoint(t)
	done := make(chan error, 1)
	go func() {
		c, err := caller.DialTones(ctx, fmt.Sprintf("sip:test@127.0.0.1:%d", port))
		if c != nil {
			c.Close()
		}
		done <- err
	}()
	ring, err := server.WaitRing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ring.AnswerClearMode(ctx); !errors.Is(err, bt.ErrMode) {
		t.Fatalf("expected incompatible offer, got %v", err)
	}
	if err := <-done; err == nil || ctx.Err() != nil {
		t.Fatalf("expected prompt SIP rejection, got %v", err)
	}
}

func TestDisjointAudioOffer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	caller, _ := endpointWith(t, sip.Config{Codecs: []string{"g726-40"}})
	server, port := endpoint(t)
	done := make(chan error, 1)
	go func() {
		a, err := caller.DialAudio(ctx, fmt.Sprintf("sip:test@127.0.0.1:%d", port))
		if a != nil {
			a.Close()
		}
		done <- err
	}()
	ring, err := server.WaitRing(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ring.AudioCodec() != "" {
		t.Fatalf("unexpected match %q", ring.AudioCodec())
	}
	if _, err := ring.AnswerAudio(ctx); !errors.Is(err, bt.ErrMode) {
		t.Fatalf("expected incompatible codec, got %v", err)
	}
	if err := <-done; !errors.Is(err, bt.ErrMode) || ctx.Err() != nil {
		t.Fatalf("expected prompt SIP rejection, got %v", err)
	}
}

func TestReadPCMDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	caller, _ := endpoint(t)
	server, port := endpoint(t)
	type result struct {
		audio bt.Audio
		err   error
	}
	incoming := make(chan result, 1)
	go func() {
		a, err := server.AcceptAudio(ctx)
		incoming <- result{a, err}
	}()
	tx, err := caller.DialAudio(ctx, fmt.Sprintf("sip:test@127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	rx := <-incoming
	if rx.err != nil {
		t.Fatal(rx.err)
	}
	defer rx.audio.Close()

	// Leave the peer silent, then reuse the same RTP socket after timeout.
	short, stop := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stop()
	read := make(chan error, 1)
	pcm := make([]int16, 160)
	go func() { read <- rx.audio.ReadPCM(short, pcm) }()
	select {
	case err := <-read:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("silent peer: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("ReadPCM ignored its deadline")
	}
	pcm[0] = 1000
	if err := tx.WritePCM(ctx, pcm); err != nil {
		t.Fatal(err)
	}
	clear(pcm)
	if err := rx.audio.ReadPCM(ctx, pcm); err != nil || pcm[0] < 900 {
		t.Fatalf("read after timeout: sample=%d, err=%v", pcm[0], err)
	}
}
