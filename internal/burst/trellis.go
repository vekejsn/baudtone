package burst

import "math"

// V.17, V.32 and V.32bis use the same eight-state trellis. In each label the
// redundant bit comes first (LSB), followed by Y1, Y2 and uncoded bits.
var nextState = [8][4]int{
	{0, 2, 3, 1}, {4, 7, 5, 6}, {1, 3, 2, 0}, {7, 4, 6, 5},
	{2, 0, 1, 3}, {6, 5, 7, 4}, {3, 1, 0, 2}, {5, 6, 4, 7},
}

// Quarter turns of each pair produce the eight subsets. The 9600 bit/s
// constellation is Table 3/V.32 with both axes scaled by two.
func constellation(pairs [][2]complex128) []complex128 {
	points := make([]complex128, 8*len(pairs))
	for i, p := range pairs {
		a, b := p[0], p[1]
		for j, z := range [...]complex128{a, b, -1i * b, -1i * a, -a, -b, 1i * b, 1i * a} {
			points[8*i+j] = z
		}
	}
	return points
}

// The same labels and coordinates apply to V.17 and V.32bis at 2400 baud.
var points = [4][]complex128{
	constellation([][2]complex128{{6 - 6i, -2 + 6i}, {-2 + 2i, 6 - 2i}}),
	constellation([][2]complex128{{-8 + 2i, -6 - 4i}, {2i, -6 + 4i}, {-6i, 2 - 4i}, {8 + 2i, 2 + 4i}}),
	constellation([][2]complex128{{7 + 1i, -5 - 1i}, {3 - 3i, -1 + 3i}, {7 - 7i, -5 + 7i}, {-1 - 7i, 3 + 7i},
		{3 + 5i, -1 - 5i}, {-1 + 1i, 3 - 1i}, {-5 + 5i, 7 - 5i}, {-5 - 3i, 7 + 3i}}),
	constellation([][2]complex128{{-8 - 3i, 9 + 2i}, {-8 + 1i, 9 - 2i}, {-4 - 3i, 5 + 2i}, {-4 + 1i, 5 - 2i},
		{4 - 3i, -3 + 2i}, {4 + 1i, -3 - 2i}, {-3i, 1 + 2i}, {1i, 1 - 2i},
		{8 - 3i, -7 + 2i}, {8 + 1i, -7 - 2i}, {-4 - 7i, 5 + 6i}, {-4 + 5i, 5 - 6i},
		{4 - 7i, -3 + 6i}, {4 + 5i, -3 - 6i}, {-7i, 1 + 6i}, {5i, 1 - 6i}}),
}

type Trellis struct{ Diff, State int }

func (c *Trellis) Encode(q, width int) complex128 {
	c.Diff = (c.Diff + q) & 3
	c.State = nextState[c.State][c.Diff]
	return points[width-3][q<<1&0x78|c.Diff<<1|c.State>>2]
}

const Traceback = 16

type Viterbi struct {
	diff   int
	path   [Traceback + 1][8]uint16
	metric [8]float64
}

func NewViterbi(seed Trellis) Viterbi {
	r := Viterbi{diff: seed.Diff}
	for i := range r.metric {
		r.metric[i] = math.Inf(1)
	}
	r.metric[seed.State] = 0
	return r
}

// Decode returns the immediate decision for tracking and a word delayed
// by Traceback symbols (-1 while the survivor history fills).
func (r *Viterbi) Decode(z complex128, width, n int) (complex128, int) {
	const depth = Traceback + 1
	p := points[width-3]
	var dist, metric [8]float64
	var label [8]int
	for i := range dist {
		dist[i], metric[i] = math.Inf(1), math.Inf(1)
	}
	for j, v := range p {
		if d := Power(v - z); d < dist[j&7] {
			dist[j&7], label[j&7] = d, j
		}
	}
	h := &r.path[n%depth]
	best := 0
	for from, m := range r.metric {
		for d, to := range nextState[from] {
			subset := 2*d | to>>2
			if cost := m + dist[subset]; cost < metric[to] {
				metric[to] = cost
				h[to] = uint16(from<<8 | label[subset])
				if cost < metric[best] {
					best = to
				}
			}
		}
	}
	for i, m := range metric {
		r.metric[i] = m - metric[best]
	}
	target := p[byte(h[best])]
	if n < Traceback {
		return target, -1
	}
	for j := range Traceback {
		best = int(r.path[(n-j)%depth][best] >> 8)
	}
	v := int(byte(r.path[(n-Traceback)%depth][best])) >> 1
	q := v&^3 | (v-r.diff)&3
	r.diff = v & 3
	return target, q
}
