package dsp

import (
	"math/rand"
	"testing"

	"baudtone/codec/g711"
)

func TestEchoSelection(t *testing.T) {
	// Retrain the same canceller as the path changes. During duplex data
	// add an independent remote signal that must survive cancellation.
	var e Echo
	rng := rand.New(rand.NewSource(32))
	var history [256]int16
	at := 0
	for _, tc := range []struct {
		name          string
		delay, second int
	}{
		{"A-law silence", -1, -1},
		{"near", 0, -1},
		{"far", 255, -1},
		{"multipath", 23, 217},
		{"removed", -1, -1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var power float64
			for i := range 4600 + 2048 {
				x := int16(rng.Intn(16001) - 8000)
				history[at&255] = x
				var y int16
				if tc.delay >= 0 {
					y = history[(at-tc.delay)&255] / 3
				}
				if tc.second >= 0 {
					y += history[(at-tc.second)&255] / 4
				}
				at++
				if i < 4600 {
					e.Cancel(x, g711.DecodeA(g711.EncodeA(y)), true)
					continue
				}
				remote := int16(rng.Intn(10001) - 5000)
				got := e.Cancel(x, remote+y, false)
				err := float64(got) - float64(remote)
				power += err * err
			}
			if e.active != (tc.delay >= 0) || e.compact != (tc.delay >= 0 && tc.second < 0) {
				t.Fatalf("active=%v compact=%v", e.active, e.compact)
			}
			if power/2048 > 50*50 || !e.active && power != 0 {
				t.Fatalf("residual power: %g", power/2048)
			}
		})
	}
}
