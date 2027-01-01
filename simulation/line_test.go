package simulation_test

import (
	"bytes"
	"context"
	"math/rand"
	"slices"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/codec/g722"
	"baudtone/simulation"
)

func TestWidebandLine(t *testing.T) {
	line, err := simulation.NewLine(simulation.Config{SampleRate: 16000, Codec: simulation.G722_56})
	if err != nil {
		t.Fatal(err)
	}
	// Both directions must match packet processing even if Process splits
	// sample pairs. The streaming line holds one sample of lookahead.
	reference := func(pcm []int16) []int16 {
		enc, _ := g722.NewEncoder(56000)
		dec, _ := g722.NewDecoder(56000)
		packet, err := enc.Encode(nil, pcm)
		if err != nil {
			t.Fatal(err)
		}
		out, err := dec.Decode([]int16{0}, packet)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	a, b := make([]int16, 641), make([]int16, 641)
	rng := rand.New(rand.NewSource(722))
	for i := range a[:640] {
		a[i], b[i] = int16(rng.Uint32()), int16(rng.Uint32())
	}
	wantA, wantB := reference(b[:640]), reference(a[:640])
	for i := 0; i < len(a); i += 73 {
		end := min(i+73, len(a))
		line.Process(a[i:end], b[i:end])
	}
	if !slices.Equal(a, wantA) || !slices.Equal(b, wantB) {
		t.Fatal("wideband line differs from two independent G.722 streams")
	}
}

func TestFractionalDelay(t *testing.T) {
	// At 8 kHz the delay is 2.5 samples. Each impulse must emerge as
	// two equal samples even when the small delay ring wraps between them.
	line, err := simulation.NewLine(simulation.Config{Delay: 312500 * time.Nanosecond})
	if err != nil {
		t.Fatal(err)
	}
	a := []int16{100, 0, 0, 0, 0, -40, 0, 0, 0}
	b := make([]int16, len(a))
	line.Process(a[:3], b[:3])
	line.Process(a[3:], b[3:])
	if want := []int16{0, 0, 50, 50, 0, 0, 0, -20, -20}; !slices.Equal(b, want) {
		t.Fatalf("delayed pulses: got %v, want %v", b, want)
	}
}

func TestRun(t *testing.T) {
	a, _ := bt.New(bt.Config{Standard: bt.V23, BufferSize: 2})
	b, _ := bt.New(bt.Config{Standard: bt.V23, Role: bt.Answer, BufferSize: 1})
	l, _ := simulation.NewLine(simulation.Config{Delay: 50 * time.Millisecond, Codec: simulation.PCMA})
	payload := []byte("originate")
	reply := bytes.Repeat([]byte{0, 255}, 60)
	result, err := simulation.Run(context.Background(), simulation.Call{Originator: a, Answerer: b, Line: l, Payload: payload, Reply: reply})
	if err != nil || !bytes.Equal(result.ReceivedByAnswerer, payload) || !bytes.Equal(result.ReceivedByOriginator, reply) {
		t.Fatal(err, result)
	}
}

func TestImpairedDuplex(t *testing.T) {
	for _, s := range []bt.Standard{bt.V21, bt.V23, bt.Bell103, bt.V22, bt.Bell212A, bt.V22bis} {
		for _, codec := range []simulation.Codec{simulation.PCMA, simulation.PCMU} {
			t.Run(s.String(), func(t *testing.T) {
				l, err := simulation.NewLine(simulation.Config{Delay: 30 * time.Millisecond, SNR: 25, ClockDriftPPM: 80, AttenuationDB: 12, FrequencyShift: 2, Codec: codec, Seed: 42})
				if err != nil {
					t.Fatal(err)
				}
				a, _ := bt.New(bt.Config{Standard: s})
				b, _ := bt.New(bt.Config{Standard: s, Role: bt.Answer})
				data := make([]byte, 64)
				rand.New(rand.NewSource(11)).Read(data)
				a.Write(data)
				b.Write(data)
				x, y := make([]int16, 173), make([]int16, 173)
				for n := 0; n < 80000; n += len(x) {
					a.Transmit(x)
					b.Transmit(y)
					l.Process(x, y)
					a.Receive(x)
					b.Receive(y)
				}
				for _, m := range []bt.Modem{a, b} {
					out := make([]byte, 100)
					n, err := m.ReadAvailable(out)
					if err != nil || !bytes.Equal(out[:n], data) {
						t.Fatalf("codec %d got %d: %v %+v", codec, n, err, m.Stats())
					}
				}
			})
		}
	}
}
