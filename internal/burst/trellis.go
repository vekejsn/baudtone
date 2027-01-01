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

// Each unit cell stores a nearest label for each subset. Squared distance
// differences are affine in z, so checking their extrema at the corners
// proves a decision for the entire cell. Search just the ambiguous subsets
// where a decision boundary crosses the cell.
const gridRadius = 10
const searchSubset = 255

type lookupGrid [2 * gridRadius][2 * gridRadius][8]byte

var nearest = func() (tables [4]lookupGrid) {
	for k, p := range points {
		for x := range tables[k] {
			for y := range tables[k][x] {
				center := complex(float64(x-gridRadius)+.5, float64(y-gridRadius)+.5)
				for s := range 8 {
					label, d := closest(p, center, s)
					for j := s; j < len(p); j += 8 {
						diff := p[j] - p[label]
						if Power(p[j]-center)-d < math.Abs(real(diff))+math.Abs(imag(diff)) {
							label = searchSubset
							break
						}
					}
					tables[k][x][y][s] = byte(label)
				}
			}
		}
	}
	return tables
}()

func closest(p []complex128, z complex128, s int) (int, float64) {
	best, d := s, Power(p[s]-z)
	for j := s + 8; j < len(p); j += 8 {
		if cost := Power(p[j] - z); cost < d {
			best, d = j, cost
		}
	}
	return best, d
}

func distances(z complex128, k int, dist *[8]float64, label *[8]byte) {
	p := points[k]
	x, y := real(z)+gridRadius, imag(z)+gridRadius
	i, j := int(x), int(y)
	// Use the original first-label tie break on and near grid lines.
	if uint(i) < 2*gridRadius && uint(j) < 2*gridRadius &&
		math.Abs(x-float64(i)-.5) < .5-1e-12 && math.Abs(y-float64(j)-.5) < .5-1e-12 {
		*label = nearest[k][i][j]
		for s, l := range label {
			if l != searchSubset {
				dist[s] = Power(p[l] - z)
			} else {
				b, d := closest(p, z, s)
				label[s], dist[s] = byte(b), d
			}
		}
		return
	}
	for s := range label {
		b, d := closest(p, z, s)
		label[s], dist[s] = byte(b), d
	}
}

// Each destination has four predecessors: all even states for 0..3
// and all odd states for 4..7. Keep them in encoder order for ties.
var incoming = func() (table [8][4]byte) {
	for from, row := range nextState {
		for d, to := range row {
			table[to][from>>1] = byte(2*d | to>>2)
		}
	}
	return table
}()

type Viterbi struct {
	diff   int
	path   [2 * Traceback][8]uint16 // power-of-two ring, including current symbol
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
	const mask = 2*Traceback - 1
	p := points[width-3]
	var dist, metric [8]float64
	var label [8]byte
	distances(z, width-3, &dist, &label)
	h := &r.path[n&mask]
	best, bestCost := 0, math.Inf(1)
	for to, row := range incoming {
		base := to >> 2
		from, s := base, row[0]&7
		cost := r.metric[base] + dist[s]
		if v := r.metric[base+2] + dist[row[1]&7]; v < cost {
			cost, from, s = v, base+2, row[1]&7
		}
		if v := r.metric[base+4] + dist[row[2]&7]; v < cost {
			cost, from, s = v, base+4, row[2]&7
		}
		if v := r.metric[base+6] + dist[row[3]&7]; v < cost {
			cost, from, s = v, base+6, row[3]&7
		}
		metric[to] = cost
		h[to] = uint16(from<<8) | uint16(label[s])
		// Global ties are resolved by predecessor, then input (Y1,Y2).
		if cost < bestCost || cost == bestCost && h[to]&0x706 < h[best]&0x706 {
			best, bestCost = to, cost
		}
	}
	for i, m := range metric {
		r.metric[i] = m - bestCost
	}
	target := p[byte(h[best])]
	if n < Traceback {
		return target, -1
	}
	for j := range Traceback {
		best = int(r.path[(n-j)&mask][best]>>8) & 7
	}
	v := int(byte(r.path[(n-Traceback)&mask][best])) >> 1
	q := v&^3 | (v-r.diff)&3
	r.diff = v & 3
	return target, q
}
