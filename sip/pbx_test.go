//go:build pbx

package sip_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/sip"
	"baudtone/stream"
	"baudtone/wav"
)

// Run inside the PBX's isolated loopback namespace via make check-pbx.
func TestPBX(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 32*time.Second)
	defer cancel()
	open := func(user string, port int) *sip.Phone {
		p, err := sip.New(sip.Config{BindPort: port, Username: user, Password: "local-test", Codecs: []string{"PCMA"}, JitterBuffer: 60 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { p.Close() })
		return p
	}
	caller, answer := open("caller", 0), open("modem", 15999)
	switch os.Getenv("BAUDTONE_PBX") {
	case "asterisk":
		reg, err := answer.Register(ctx, "sip:modem@127.0.0.1:5060", sip.RegisterOptions{Expiry: 4 * time.Second, KeepAlive: time.Second})
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := reg.Close(); err != nil {
				t.Error(err)
			}
		}()
		// The original binding must expire before Asterisk looks up the contact.
		select {
		case <-time.After(5 * time.Second):
		case <-reg.Done():
			t.Fatal("registration ended before dial")
		}
	case "freeswitch":
	default:
		t.Skip("use make check-pbx")
	}
	t.Run("duplex", func(t *testing.T) { pbxDuplex(t, ctx, caller, answer) })
	t.Run("recording", func(t *testing.T) { pbxRecording(t, ctx, caller, answer) })
}

func pbxDuplex(t *testing.T, ctx context.Context, caller, answer *sip.Phone) {
	cfg := bt.Config{Standard: bt.V32bis, Link: bt.V42bis}
	type result struct {
		c   *stream.Conn
		err error
	}
	ready := make(chan result, 1)
	go func() { c, err := answer.Accept(ctx, cfg); ready <- result{c, err} }()
	a, err := caller.Dial(ctx, "sip:200@127.0.0.1:5060", cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	r := <-ready
	if r.err != nil {
		t.Fatal(r.err)
	}
	b := r.c
	defer b.Close()
	ends := []*stream.Conn{a, b}
	var data [2][]byte
	for i, c := range ends {
		if c.AudioCodec() != "PCMA" || !c.Stats().Link.TxCompression || c.Stats().RxBitRate != 14400 {
			t.Fatal(c.AudioCodec(), c.Stats())
		}
		c.SetDeadline(time.Now().Add(5 * time.Second))
		data[i] = make([]byte, 1024)
		for j := range data[i] {
			data[i][j] = byte(j + 71*i)
		}
		if n, err := c.Write(data[i]); err != nil || n != len(data[i]) {
			t.Fatalf("write %d: %v", n, err)
		}
	}
	for i, c := range ends {
		got := make([]byte, len(data[1-i]))
		if _, err := io.ReadFull(c, got); err != nil || !bytes.Equal(got, data[1-i]) {
			t.Fatalf("read: %v, stats %+v", err, c.Stats())
		}
		if err := c.Drain(ctx); err != nil {
			t.Fatal(err)
		}
		t.Logf("%d bytes, %d bit/s, RTP %+v", len(got), c.Stats().RxBitRate, c.RTPStats())
	}
}

// Capture the PBX's actual received waveform. Replay from the finalized
// WAV so the receiver cannot depend on the live RTP or transmitter state.
func pbxRecording(t *testing.T, ctx context.Context, caller, answer *sip.Phone) {
	cfg := bt.Config{Standard: bt.V22bis, Training: bt.TrainingConfig{BypassHandshake: true}}
	tx, err := bt.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	want := []byte("BaudTone\x00\xff PBX recording")
	if _, err := tx.Write(want); err != nil {
		t.Fatal(err)
	}
	sent := make(chan error, 1)
	go func() {
		a, err := caller.DialAudio(ctx, "sip:200@127.0.0.1:5060")
		if err == nil {
			defer a.Close()
			var pcm [160]int16
			for i := range 90 {
				if i >= 15 {
					if err = tx.Transmit(pcm[:]); err != nil {
						break
					}
				}
				if err = a.WritePCM(ctx, pcm[:]); err != nil {
					break
				}
			}
		}
		sent <- err
	}()
	a, err := answer.AcceptAudio(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	file, err := os.CreateTemp(t.TempDir(), "received-*.wav")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	w, err := wav.NewWriter(file, 8000)
	if err != nil {
		t.Fatal(err)
	}
	var pcm [160]int16
	for range 78 {
		if err := a.ReadPCM(ctx, pcm[:]); err != nil {
			t.Fatal(err)
		}
		if err := w.WritePCM(pcm[:]); err != nil {
			t.Fatal(err)
		}
	}
	if err := <-sent; err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	r, err := wav.NewReader(file)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Role, cfg.SampleRate = bt.Answer, r.SampleRate
	rx, err := bt.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer rx.Close()
	for {
		n, err := r.ReadPCM(pcm[:])
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if err := rx.Receive(pcm[:n]); err != nil {
			t.Fatal(err)
		}
	}
	got := make([]byte, len(want)+1)
	n, err := rx.ReadAvailable(got)
	if err != nil || !bytes.Equal(got[:n], want) {
		t.Fatalf("replayed %x: %v", got[:n], err)
	}
}
