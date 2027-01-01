package baudtone_test

import (
	"bytes"
	"context"
	"math"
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
	cfg := bt.Config{Standard: bt.V32bis, Training: bt.TrainingConfig{AutoRetrain: true}}
	a := newModem(t, cfg)
	cfg.Role = bt.Answer
	b := newModem(t, cfg)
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
	if a.Stats().TxBitRate != 9600 || b.Stats().TxBitRate != 9600 || a.Stats().Retrains+b.Stats().Retrains != 0 {
		t.Fatalf("rates %d/%d", a.Stats().TxBitRate, b.Stats().TxBitRate)
	}
}

func TestV32bisRetrain(t *testing.T) {
	for _, impaired := range []int{0, 1} {
		t.Run([]string{"caller", "answer"}[impaired], func(t *testing.T) {
			cfg := bt.Config{Standard: bt.V32bis, Link: bt.V42bis, Training: bt.TrainingConfig{AutoRetrain: true}}
			a := newModem(t, cfg)
			cfg.Role = bt.Answer
			b := newModem(t, cfg)
			line, err := simulation.NewLine(simulation.Config{EchoGain: .35, EchoDelay: 20 * time.Millisecond, Delay: 17 * time.Millisecond, Codec: simulation.PCMA})
			if err != nil {
				t.Fatal(err)
			}
			var pcm [2][160]int16
			rng := rand.New(rand.NewSource(11))
			step := func(noisy bool) {
				t.Helper()
				if err := a.Transmit(pcm[0][:]); err != nil {
					t.Fatal(err)
				}
				if err := b.Transmit(pcm[1][:]); err != nil {
					t.Fatal(err)
				}
				line.Process(pcm[0][:], pcm[1][:])
				if noisy {
					for i := range pcm[impaired] {
						pcm[impaired][i] += int16(rng.NormFloat64() * 1100)
					}
				}
				if err := a.Receive(pcm[0][:]); err != nil {
					t.Fatal(err)
				}
				if err := b.Receive(pcm[1][:]); err != nil {
					t.Fatal(err)
				}
			}
			for range 400 {
				step(false)
			}
			if !a.Carrier() || !b.Carrier() || a.Stats().TxBitRate != 14400 || a.Stats().Retrains+b.Stats().Retrains != 0 {
				t.Fatal("initial link", a.Stats(), b.Stats())
			}
			for attempt, rate := range []int{12000, 9600} {
				payload := make([]byte, 4096)
				rng.Read(payload)
				for _, m := range []bt.Modem{a, b} {
					if _, err := m.Write(payload); err != nil {
						t.Fatal(err)
					}
				}
				for range 40 {
					step(true)
					if a.Stats().Retrains+b.Stats().Retrains > uint64(attempt*2) {
						break
					}
				}
				for range 500 {
					step(false)
				}
				for _, m := range []bt.Modem{a, b} {
					s := m.Stats()
					if !m.Carrier() || s.Retrains != uint64(attempt+1) || s.TxBitRate != rate || !s.Link.TxCompression {
						t.Fatalf("retrain: %v %+v / %+v", m.State(), a.Stats(), b.Stats())
					}
					check(t, m, payload)
				}
			}
			// A new call on the same pair must start with the original rate
			// offer and fresh queues, even after fallback on an echoing line.
			if _, err := a.Write([]byte("unread")); err != nil {
				t.Fatal(err)
			}
			for range 50 {
				step(false)
			}
			for _, m := range []bt.Modem{a, b} {
				if _, err := m.Write([]byte("previous call")); err != nil {
					t.Fatal(err)
				}
				if err := m.Reset(); err != nil {
					t.Fatal(err)
				}
			}
			up, down := []byte("caller"), []byte("answer")
			clean, err := simulation.NewLine(simulation.Config{})
			if err != nil {
				t.Fatal(err)
			}
			res, err := simulation.Run(context.Background(), simulation.Call{
				Originator: a, Answerer: b, Line: clean, Payload: up, Reply: down,
			})
			if err != nil || !bytes.Equal(res.ReceivedByOriginator, down) || !bytes.Equal(res.ReceivedByAnswerer, up) {
				t.Fatalf("new call after reset: %v, received %q/%q", err, res.ReceivedByOriginator, res.ReceivedByAnswerer)
			}
			for _, m := range []bt.Modem{a, b} {
				if s := m.Stats(); s.TxBitRate != 14400 || s.Retrains != 0 {
					t.Fatalf("retained rate or retrain state: %+v", s)
				}
			}
		})
	}
}

func TestV32bisRetrainTimeout(t *testing.T) {
	cfg := bt.Config{Standard: bt.V32bis, Training: bt.TrainingConfig{AutoRetrain: true, Timeout: 9 * time.Second}}
	a := newModem(t, cfg)
	cfg.Role = bt.Answer
	b := newModem(t, cfg)
	var x, y [160]int16
	for range 500 {
		if a.Transmit(x[:]) != nil || b.Transmit(y[:]) != nil || a.Receive(y[:]) != nil || b.Receive(x[:]) != nil {
			t.Fatal("initial exchange failed")
		}
	}
	if !a.Carrier() || !b.Carrier() {
		t.Fatal("no initial carrier")
	}
	// Silence is a lost carrier, not a retrain request.
	if err := a.Receive(make([]int16, 1600)); err != bt.ErrDisconnected || a.Stats().Retrains != 0 {
		t.Fatal(err, a.Stats())
	}
	// The answerer sees AA after the original setup deadline, but the
	// caller never completes the retrain. The timeout starts at detection.
	for i := range x {
		x[i] = int16(5000 * math.Sin(2*math.Pi*1800*float64(i)/8000))
	}
	for range 4 {
		if err := b.Receive(x[:]); err != nil {
			t.Fatal(err)
		}
	}
	if b.Carrier() || b.TxIdle() || b.Stats().Retrains != 1 {
		t.Fatal("did not enter recovery", b.Stats())
	}
	if err := b.Receive(make([]int16, 8*8000)); err != nil {
		t.Fatal(err)
	}
	if err := b.Receive(make([]int16, 8000)); err != bt.ErrTimeout || b.State() != bt.Disconnected {
		t.Fatal("missing recovery timeout", err, b.Stats())
	}
	var events [128]bt.Event
	n := b.ReadEvents(events[:])
	if n == 0 || events[n-1].Type != bt.TrainingFailed || events[n-1].Err != bt.ErrTimeout {
		t.Fatal(events[:n])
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
