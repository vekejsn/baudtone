package v17_test

import (
	"math/rand"
	"testing"

	"baudtone/modulation/v17"
	"baudtone/simulation"
)

func TestBursts(t *testing.T) {
	for _, rate := range []int{7200, 9600, 12000, 14400} {
		for _, short := range []bool{false, true} {
			tx, rx := v17.NewTransmitter(rate, short), v17.NewReceiver(rate, short)
			src := make([]byte, rate*4)
			rand.New(rand.NewSource(17)).Read(src)
			n, m, bad := 0, 0, 0
			get := func() byte {
				if n >= len(src) {
					return 1
				}
				n++
				return src[n-1] & 1
			}
			put := func(b byte) {
				if m < len(src) && b != src[m]&1 {
					bad++
				}
				m++
			}
			line, err := simulation.NewLine(simulation.Config{Codec: simulation.PCMA, SNR: 32, FrequencyShift: 1, ClockDriftPPM: 40})
			if err != nil {
				t.Fatal(err)
			}
			var a, b [160]int16
			for range 300 {
				for i := range a {
					a[i] = tx.Next(get)
				}
				clear(b[:])
				line.Process(a[:], b[:])
				for _, x := range b {
					rx.Push(x, put)
				}
			}
			if bad != 0 || m < len(src) {
				t.Errorf("rate %d short=%v got %d bits, %d wrong", rate, short, m, bad)
			}
		}
	}
}
