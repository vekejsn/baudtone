package baudtone_test

import (
	"bytes"
	"context"
	"math/cmplx"
	"math/rand"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/simulation"
)

func TestQueuedBreakAfterNegotiation(t *testing.T) {
	firstByte := func(peer bt.Standard, duration time.Duration) time.Duration {
		t.Helper()
		a := newModem(t, bt.Config{Standard: bt.V22bis})
		b := newModem(t, bt.Config{Standard: peer, Role: bt.Answer})
		if duration > 0 {
			if err := a.SendBreak(duration); err != nil {
				t.Fatal(err)
			}
			if a.TxIdle() {
				t.Fatal("pending BREAK reported idle")
			}
		}
		if _, err := a.Write([]byte("X")); err != nil {
			t.Fatal(err)
		}
		var x, y [80]int16
		for i := 1; i <= 500; i++ {
			if err := a.Transmit(x[:]); err != nil {
				t.Fatal(err)
			}
			if err := b.Transmit(y[:]); err != nil {
				t.Fatal(err)
			}
			if err := a.Receive(y[:]); err != nil {
				t.Fatal(err)
			}
			if err := b.Receive(x[:]); err != nil {
				t.Fatal(err)
			}
			if b.Stats().RxBytes != 0 {
				check(t, b, []byte("X"))
				if duration > 0 && b.Stats().Breaks != 1 {
					t.Fatal("missing BREAK")
				}
				return time.Duration(i) * 10 * time.Millisecond
			}
		}
		t.Fatal("no byte received")
		return 0
	}
	for _, peer := range []bt.Standard{bt.V22, bt.V22bis} {
		const duration = 100 * time.Millisecond
		delay := firstByte(peer, duration) - firstByte(peer, 0)
		// Two trailing mark bits may move delivery into the next block.
		if delay < duration || delay > duration+10*time.Millisecond {
			t.Errorf("%s peer: BREAK delayed data by %s", peer, delay)
		}
	}
}

func TestV22bisRates(t *testing.T) {
	for _, tt := range []struct {
		originator, answerer bt.Standard
		rate                 int
	}{
		{bt.V22bis, bt.V22bis, 2400},
		{bt.V22, bt.V22bis, 1200},
		{bt.V22bis, bt.V22, 1200},
	} {
		t.Run(tt.originator.String()+"-"+tt.answerer.String(), func(t *testing.T) {
			// At -36 dBm0 an inner 16-QAM point is below the default
			// -42 dBm0 carrier threshold; the average remains above it.
			a := newModem(t, bt.Config{Standard: tt.originator, BufferSize: 1, TxLevelDBm0: -36})
			b := newModem(t, bt.Config{Standard: tt.answerer, Role: bt.Answer, BufferSize: 1, TxLevelDBm0: -36})
			line, err := simulation.NewLine(simulation.Config{Codec: simulation.PCMU})
			if err != nil {
				t.Fatal(err)
			}
			call := simulation.Call{Originator: a, Answerer: b, Line: line, Payload: []byte("caller"), Reply: []byte("answerer")}
			res, err := simulation.Run(context.Background(), call)
			if err != nil || !bytes.Equal(res.ReceivedByOriginator, call.Reply) || !bytes.Equal(res.ReceivedByAnswerer, call.Payload) {
				t.Fatalf("exchange: %+v, %v", res, err)
			}
			for _, m := range []bt.Modem{a, b} {
				s := m.Stats()
				if s.TxBitRate != tt.rate || s.RxBitRate != tt.rate {
					t.Fatalf("expected %d, got %+v", tt.rate, s)
				}
				if m.Config().Standard == bt.V22bis {
					var events [16]bt.Event
					count := 0
					for _, e := range events[:m.ReadEvents(events[:])] {
						if e.Type == bt.RateNegotiated && int(e.Value) == tt.rate {
							count++
						}
					}
					if count != 1 {
						t.Fatalf("got %d rate events", count)
					}
				}
				if err := m.Reset(); err != nil || m.Stats().TxBitRate != 0 {
					t.Fatal("rate persisted across reset")
				}
			}
		})
	}
}

func TestV22bisDispersiveLine(t *testing.T) {
	const rate = 8000
	a := newModem(t, bt.Config{Standard: bt.V22bis})
	b := newModem(t, bt.Config{Standard: bt.V22bis, Role: bt.Answer})
	data := make([]byte, 1024)
	rand.New(rand.NewSource(47)).Read(data)
	if _, err := a.Write(data); err != nil {
		t.Fatal(err)
	}
	var x, y [160]int16
	// A delayed copy of the transmitted signal, not the other endpoint:
	// roughly one symbol of postcursor intersymbol interference.
	var path [13]int16
	pos := 0
	for range 350 {
		a.Transmit(x[:])
		b.Transmit(y[:])
		for i, s := range x {
			x[i] = s + int16(0.3*float64(path[pos]))
			path[pos] = s
			pos = (pos + 1) % len(path)
		}
		if err := b.Receive(x[:]); err != nil {
			t.Fatal(err)
		}
		if err := a.Receive(y[:]); err != nil {
			t.Fatal(err)
		}
	}
	check(t, b, data)
	s := b.Stats()
	var sideTaps float64
	for i, c := range s.Equalizer {
		if i != len(s.Equalizer)/2 {
			sideTaps += cmplx.Abs(c)
		}
	}
	if s.RxBitRate != 2400 || !(sideTaps > 0.1) || !(s.SNR > 10) {
		t.Fatalf("equalizer did not converge: %+v", s)
	}
	if err := b.Receive(make([]int16, rate/4)); err != bt.ErrDisconnected || b.Carrier() {
		t.Fatalf("carrier retained after silence: %v", err)
	}
	if n, _ := b.ReadAvailable(make([]byte, 16)); n != 0 {
		t.Fatalf("%d stray bytes after carrier loss", n)
	}
}
