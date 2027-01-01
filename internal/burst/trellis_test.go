package burst

import (
	"math"
	"math/rand"
	"testing"
)

// Keep a complete history per state, rather than tracing predecessor
// links. Scan every point in label order, including for tied distances.
type referencePath struct {
	cost   float64
	labels [Traceback + 1]byte
}

func TestViterbiAgainstFullSearch(t *testing.T) {
	rng := rand.New(rand.NewSource(32))
	for k, p := range points {
		seed := Trellis{Diff: 3, State: 5}
		decoder := NewViterbi(seed)
		diff := seed.Diff
		var paths [8]referencePath
		for i := range paths {
			paths[i].cost = math.Inf(1)
		}
		paths[seed.State].cost = 0
		n := 0
		check := func(z complex128) {
			var dist [8]float64
			var labels [8]byte
			var next [8]referencePath
			for i := range next {
				dist[i], next[i].cost = math.Inf(1), math.Inf(1)
			}
			for i, v := range p {
				if d := Power(v - z); d < dist[i&7] {
					dist[i&7], labels[i&7] = d, byte(i)
				}
			}
			var gotDist [8]float64
			var gotLabels [8]byte
			distances(z, k, &gotDist, &gotLabels)
			if gotLabels != labels || gotDist != dist {
				t.Fatalf("width %d at %v: labels %v, want %v; distances %v, want %v", k+3, z, gotLabels, labels, gotDist, dist)
			}
			bestCost, best := math.Inf(1), 0
			for from, path := range paths {
				for d, to := range nextState[from] {
					s := 2*d | to>>2
					cost := path.cost + dist[s]
					if cost < next[to].cost {
						next[to].cost = cost
						copy(next[to].labels[:], path.labels[1:])
						next[to].labels[Traceback] = labels[s]
						if cost < bestCost {
							bestCost, best = cost, to
						}
					}
				}
			}
			for i := range next {
				next[i].cost -= bestCost
			}
			paths = next
			h := paths[best].labels
			want := -1
			if n >= Traceback {
				v := int(h[0] >> 1)
				want, diff = v&^3|(v-diff)&3, v&3
			}
			got, word := decoder.Decode(z, k+3, n)
			if got != p[h[Traceback]] || word != want {
				t.Fatalf("width %d symbol %d at %v: got (%v, %d), want (%v, %d)", k+3, n, z, got, word, p[h[Traceback]], want)
			}
			n++
		}
		// Traverse every cell, grid line and vertex, including the outer rim.
		for x := -22; x <= 22; x++ {
			for y := -22; y <= 22; y++ {
				check(complex(float64(x)/2, float64(y)/2))
			}
		}
		for range 10000 {
			check(p[rng.Intn(len(p))] + complex(rng.NormFloat64(), rng.NormFloat64()))
		}
	}
}
