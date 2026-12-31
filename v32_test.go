package baudtone_test

import (
	"bytes"
	"context"
	"math/rand"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/simulation"
)

func TestV32Duplex(t *testing.T) {
	for _, tc := range []struct {
		caller, answer bt.Standard
		rate           int
		link           bt.LinkMode
	}{
		{bt.V32, bt.V32, 9600, bt.NoLink},
		{bt.V32, bt.V32At4800, 4800, bt.NoLink},
		{bt.V32At4800, bt.V32, 4800, bt.NoLink},
		{bt.V32, bt.V32, 9600, bt.V42bis},
		{bt.V32bis, bt.V32bis, 14400, bt.NoLink},
		{bt.V32bisAt12000, bt.V32bis, 12000, bt.NoLink},
		{bt.V32bis, bt.V32bisAt9600, 9600, bt.NoLink},
		{bt.V32bisAt7200, bt.V32bis, 7200, bt.NoLink},
		{bt.V32bis, bt.V32bisAt4800, 4800, bt.NoLink},
		{bt.V32bis, bt.V32, 9600, bt.NoLink},
		{bt.V32, bt.V32bisAt7200, 4800, bt.NoLink},
		{bt.V32bis, bt.V32bis, 14400, bt.V42bis},
	} {
		name := tc.caller.String() + "/" + tc.answer.String()
		if tc.link == bt.V42bis {
			name += "/v42bis"
		}
		t.Run(name, func(t *testing.T) {
			a := newModem(t, bt.Config{Standard: tc.caller, Link: tc.link})
			b := newModem(t, bt.Config{Standard: tc.answer, Role: bt.Answer, Link: tc.link})
			line, err := simulation.NewLine(simulation.Config{
				EchoGain: .35, EchoDelay: 20 * time.Millisecond, Delay: 17 * time.Millisecond,
				Codec: simulation.PCMU, SNR: 32, ClockDriftPPM: 40, FrequencyShift: 1, Seed: 1,
			})
			if err != nil {
				t.Fatal(err)
			}
			rng := rand.New(rand.NewSource(32))
			up, down := make([]byte, 4096), make([]byte, 4096)
			rng.Read(up)
			rng.Read(down)
			result, err := simulation.Run(context.Background(), simulation.Call{Originator: a, Answerer: b, Line: line, Payload: up, Reply: down})
			if err != nil || !bytes.Equal(result.ReceivedByOriginator, down) || !bytes.Equal(result.ReceivedByAnswerer, up) {
				t.Fatalf("duplex exchange: %v, caller %+v, answer %+v", err, a.Stats(), b.Stats())
			}
			for _, m := range []bt.Modem{a, b} {
				s := m.Stats()
				if s.TxBitRate != tc.rate || s.RxBitRate != tc.rate || s.CarrierFrequency != 1800 || s.FramingErrors != 0 || s.Overflows != 0 {
					t.Fatal(s)
				}
				if tc.link == bt.V42bis && !s.Link.TxCompression {
					t.Fatal(s.Link)
				}
			}
		})
	}
}

func TestV32bisNoiseFallback(t *testing.T) {
	// Both endpoints allow 14400. At 20 dB the training sequence should
	// limit the negotiated rate even without a user-specified rate cap.
	a := newModem(t, bt.Config{Standard: bt.V32bis})
	b := newModem(t, bt.Config{Standard: bt.V32bis, Role: bt.Answer})
	line, err := simulation.NewLine(simulation.Config{Codec: simulation.PCMA, SNR: 20, EchoGain: .35, EchoDelay: 20 * time.Millisecond, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	up, down := make([]byte, 8192), make([]byte, 8192)
	rng := rand.New(rand.NewSource(1))
	rng.Read(up)
	rng.Read(down)
	result, err := simulation.Run(context.Background(), simulation.Call{Originator: a, Answerer: b, Line: line, Payload: up, Reply: down})
	if err != nil || !bytes.Equal(result.ReceivedByOriginator, down) || !bytes.Equal(result.ReceivedByAnswerer, up) {
		t.Fatalf("noisy line: %v, caller %+v, answer %+v", err, a.Stats(), b.Stats())
	}
	if a.Stats().TxBitRate != 9600 || b.Stats().TxBitRate != 9600 {
		t.Fatalf("rates %d/%d", a.Stats().TxBitRate, b.Stats().TxBitRate)
	}
}

func TestV32QueuedDataAndLoss(t *testing.T) {
	a := newModem(t, bt.Config{Standard: bt.V32})
	b := newModem(t, bt.Config{Standard: bt.V32, Role: bt.Answer})
	for _, m := range []bt.Modem{a, b} {
		if _, err := m.Write([]byte("ready")); err != nil {
			t.Fatal(err)
		}
	}
	var x, y [100]int16
	for range 800 {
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
		if a.Stats().RxBytes >= 5 && b.Stats().RxBytes >= 5 {
			break
		}
	}
	for _, m := range []bt.Modem{a, b} {
		check(t, m, []byte("ready"))
		if err := m.Receive(make([]int16, 1600)); err != bt.ErrDisconnected {
			t.Fatalf("loss: %v", err)
		}
		if m.Stats().RxBytes != 5 {
			t.Fatalf("spurious data on carrier loss: %+v", m.Stats())
		}
		if err := m.Reset(); err != nil || m.State() != bt.Idle || m.Stats().TxBitRate != 0 {
			t.Fatalf("reset: %v", err)
		}
	}
}
