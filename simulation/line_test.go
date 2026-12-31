package simulation_test

import (
	"bytes"
	"context"
	"math/rand"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/simulation"
)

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
