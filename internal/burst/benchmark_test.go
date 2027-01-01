package burst

import (
	"math/rand"
	"strconv"
	"testing"
)

// Use noisy symbols: ideal points alone land exactly on grid boundaries
// and would only exercise the tie-breaking path.
func BenchmarkViterbi(b *testing.B) {
	for width := 3; width <= 6; width++ {
		b.Run(strconv.Itoa(2400*width), func(b *testing.B) {
			rng := rand.New(rand.NewSource(32))
			var symbols [4096]complex128
			var encoder Trellis
			for i := range symbols {
				z := encoder.Encode(rng.Intn(1<<width), width)
				symbols[i] = z + .2*complex(rng.NormFloat64(), rng.NormFloat64())
			}
			decoder := NewViterbi(Trellis{})
			b.ReportAllocs()
			b.ResetTimer()
			for n := range b.N {
				decoder.Decode(symbols[n%len(symbols)], width, n)
			}
		})
	}
}

func BenchmarkMatched(b *testing.B) {
	for _, baud := range []int{1200, 1600, 2400} {
		b.Run(strconv.Itoa(baud), func(b *testing.B) {
			beta := .5
			if baud == 2400 {
				beta = .25
			}
			r := NewMatched(baud, 1800, beta)
			b.ReportAllocs()
			b.ResetTimer()
			for n := range b.N {
				r.Push(int16(n * 437))
			}
		})
	}
}
