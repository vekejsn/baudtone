//go:build soak

package tests

import (
	"bytes"
	"context"
	"math/rand"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/dsp"
	"baudtone/simulation"
)

// Inject a single burst during the transfer, long enough for this receiver
// to request retraining. Leave the opposite direction and the handshake clean.
type noisyReceiver struct {
	bt.Modem
	after uint64
	rng   *rand.Rand
}

func (m *noisyReceiver) Receive(pcm []int16) error {
	if m.rng != nil {
		before := m.Stats()
		if before.RxBytes >= m.after {
			for i, x := range pcm {
				pcm[i] = dsp.Clip(float64(x) + 1100*m.rng.NormFloat64())
			}
			err := m.Modem.Receive(pcm)
			if m.Stats().Retrains > before.Retrains {
				m.rng = nil
			}
			return err
		}
	}
	return m.Modem.Receive(pcm)
}

func TestRetrainSoak(t *testing.T) {
	retrainTransfer(t, 1<<20)
}

func retrainTransfer(t *testing.T, size int) {
	end := func(role bt.Role, after uint64) *noisyReceiver {
		m, err := bt.New(bt.Config{Standard: bt.V32bis, Role: role, Link: bt.V42bis, Training: bt.TrainingConfig{AutoRetrain: true}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { m.Close() })
		return &noisyReceiver{m, after, rand.New(rand.NewSource(11 + int64(role)))}
	}
	a, b := end(bt.Originate, uint64(size/4)), end(bt.Answer, uint64(3*size/4))
	line, err := simulation.NewLine(simulation.Config{Codec: simulation.PCMA, EchoGain: .35, EchoDelay: 20 * time.Millisecond, Delay: 17 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	up, down := make([]byte, size), make([]byte, size)
	rng := rand.New(rand.NewSource(32))
	rng.Read(up)
	rng.Read(down)
	r, err := simulation.Run(context.Background(), simulation.Call{
		Originator: a, Answerer: b, Line: line, Payload: up, Reply: down, Timeout: time.Duration(size>>20) * 30 * time.Minute,
	})
	t.Logf("%v simulated, received %d/%d bytes, %d/%d retrains, %d retransmissions", r.Duration,
		len(r.ReceivedByOriginator), len(r.ReceivedByAnswerer), a.Stats().Retrains, b.Stats().Retrains,
		a.Stats().Link.Retransmissions+b.Stats().Link.Retransmissions)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(up, r.ReceivedByAnswerer) || !bytes.Equal(down, r.ReceivedByOriginator) {
		t.Fatal("duplex payload mismatch")
	}
	for _, m := range []*noisyReceiver{a, b} {
		s := m.Stats()
		if m.rng != nil || s.Retrains != 2 || s.TxBitRate != 9600 || !s.Link.TxCompression || !m.TxIdle() || s.Overflows != 0 {
			t.Fatalf("recovery failed: %+v", s)
		}
	}
}
