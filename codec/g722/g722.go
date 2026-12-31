// Package g722 implements ITU-T G.722 sub-band ADPCM at 48, 56 and 64 kbit/s.
// The wideband interface uses signed 16-bit, 16 kHz PCM. The low-band
// interface operates at 8 kHz without the quadrature mirror filters.
package g722

import (
	"errors"

	"baudtone/internal/adpcm"
)

// Encoder preserves the filter and predictor history of one PCM stream.
type Encoder struct{ state }

// Decoder preserves the filter and predictor history of one codeword stream.
type Decoder struct{ state }

type state struct {
	low, high band
	filter    qmf
	width     int
}

func initial(rate int) (state, error) {
	if rate != 48000 && rate != 56000 && rate != 64000 {
		return state{}, errors.New("g722: unsupported bit rate")
	}
	return state{low: band{step: 32}, high: band{step: 8}, width: rate / 8000}, nil
}

// NewEncoder accepts 48000, 56000 or 64000 bit/s.
func NewEncoder(rate int) (*Encoder, error) {
	s, err := initial(rate)
	if err != nil {
		return nil, err
	}
	return &Encoder{s}, nil
}

// NewDecoder accepts the same bit rates as NewEncoder.
func NewDecoder(rate int) (*Decoder, error) {
	s, err := initial(rate)
	if err != nil {
		return nil, err
	}
	return &Decoder{s}, nil
}

// Encode appends a wideband packet. Each pair of samples yields one
// codeword. At 48 and 56 kbit/s the words are packed low bits first.
func (e *Encoder) Encode(dst []byte, pcm []int16) ([]byte, error) {
	if len(pcm)%2 != 0 {
		return dst, adpcm.ErrPacket
	}
	return adpcm.Pack(dst, len(pcm)/2, e.width, false, func(i int) byte { return e.EncodePair(pcm[2*i], pcm[2*i+1]) })
}

// Decode appends wideband PCM. Partial codewords are rejected before decoding.
func (d *Decoder) Decode(dst []int16, packet []byte) ([]int16, error) {
	err := adpcm.Unpack(packet, d.width, false, func(word byte) {
		x, y := d.DecodePair(word)
		dst = append(dst, x, y)
	})
	return dst, err
}

// EncodePair compresses two consecutive 16 kHz samples into one
// right-aligned codeword, before packet packing.
func (e *Encoder) EncodePair(first, second int16) byte {
	a, b := e.filter.push(int(second), int(first))
	low := sat15((a + b) >> 14)
	high := sat15((a - b) >> 14)
	return e.encode(low, e.high.quantizeHigh(high))
}

// EncodeLow compresses one 8 kHz sample with an idle upper band.
func (e *Encoder) EncodeLow(x int16) byte { return e.encode(int(x)>>1, 3) }

func (e *Encoder) encode(low, highCode int) byte {
	code := e.low.quantizeLow(low)
	e.low.updateLow(code >> 2)
	return byte((highCode<<6 | code) >> (8 - e.width))
}

// DecodePair reconstructs two consecutive 16 kHz samples from an unpacked word.
func (d *Decoder) DecodePair(word byte) (int16, int16) {
	low := d.decodeLow(word)
	high := d.high.updateHigh(int(word) >> (d.width - 2) & 3)
	a, b := d.filter.push(low-high, low+high)
	return int16(sat(a >> 11)), int16(sat(b >> 11))
}

// DecodeLow reconstructs only the 8 kHz lower band of an unpacked word.
func (d *Decoder) DecodeLow(word byte) int16 {
	return int16(d.decodeLow(word) * 2)
}

func (d *Decoder) decodeLow(word byte) int {
	width := d.width - 2
	code := int(word) & (1<<width - 1)
	// All three modes adapt using only the top four lower-band bits.
	delta := lowLevel(code, width) * d.low.step >> 12
	out := sat15(d.low.estimate + delta)
	d.low.updateLow(code >> (width - 4))
	return out
}

// Table 11/G.722. The odd polyphase taps are the even taps in reverse.
var taps = [12]int{3, -11, 12, 32, -210, 951, 3876, -805, 362, -156, 53, -11}

type qmf struct{ even, odd [12]int }

func (q *qmf) push(even, odd int) (a, b int) {
	copy(q.even[1:], q.even[:])
	copy(q.odd[1:], q.odd[:])
	q.even[0], q.odd[0] = even, odd
	for i, h := range taps {
		a += q.even[i] * h
		b += q.odd[11-i] * h
	}
	return
}

// Quantizer intervals and log-to-linear conversion, Tables 14–15/G.722.
var decision = [...]int{35, 72, 110, 150, 190, 233, 276, 323, 370, 422, 473, 530, 587, 650, 714, 786, 858, 940, 1023, 1121, 1219, 1339, 1458, 1612, 1765, 1980, 2195, 2557, 2919}
var levels = [3][]int{
	{0, 150, 323, 530, 786, 1121, 1612, 2557},
	{35, 110, 190, 276, 370, 473, 587, 714, 858, 1023, 1219, 1458, 1765, 2195, 2919},
	{17, 54, 91, 130, 170, 211, 254, 300, 347, 396, 447, 501, 558, 618, 682, 750, 822, 899, 982, 1072, 1170, 1279, 1399, 1535, 1689, 1873, 2088, 2376, 2738, 3101},
}
var lowWeights = [...]int{-60, -30, 58, 172, 334, 538, 1198, 3042}
var linear = [...]int{2048, 2093, 2139, 2186, 2233, 2282, 2332, 2383, 2435, 2489, 2543, 2599, 2656, 2714, 2774, 2834, 2896, 2960, 3025, 3091, 3158, 3228, 3298, 3371, 3444, 3520, 3597, 3676, 3756, 3838, 3922, 4008}

func sat(x int) int   { return min(32767, max(-32768, x)) }
func sat15(x int) int { return min(16383, max(-16384, x)) }

type band struct {
	step, logStep    int
	estimate, zero   int
	a1, a2, previous int
	sign1, sign2     bool
	b, diff          [6]int
}

func (b *band) quantizeLow(x int) int {
	err := sat(x - b.estimate)
	mag := err ^ (err >> 15)
	interval := 1
	for _, q := range decision {
		if mag < q*b.step>>12 {
			break
		}
		interval++
	}
	if err >= 0 {
		return 62 - interval
	}
	if interval <= 2 {
		return 64 - interval
	}
	return 34 - interval
}

// Tables 17–19 map the positive and negative intervals in opposite
// order, with special small negative values at the ends of the table.
func lowLevel(code, width int) int {
	table := levels[width-4]
	half := 1 << (width - 1)
	if width == 4 {
		if code == 0 {
			return 0
		}
		if code < 8 {
			return -table[8-code]
		}
		return table[15-code]
	}
	if code < half/8 {
		return -table[0]
	}
	if code < half {
		return -table[half+half/16-1-code]
	}
	if code >= half+len(table) {
		return -table[2*half-1-code]
	}
	return table[half+len(table)-1-code]
}

func (b *band) updateLow(code int) {
	delta := lowLevel(code, 4) * b.step >> 12
	index := 15 - code
	if code < 8 {
		index = (8 - code) & 7
	}
	b.update(delta, lowWeights[index], 9)
}

func (b *band) quantizeHigh(x int) int {
	err := sat(x - b.estimate)
	code := 0
	if err >= 0 {
		code = 2
	}
	if err^(err>>15) < 564*b.step>>12 {
		code++
	}
	b.updateHigh(code)
	return code
}

func (b *band) updateHigh(code int) int {
	level := [4]int{-926, -202, 926, 202}[code]
	delta := level * b.step >> 12
	out := sat15(b.estimate + delta)
	b.update(delta, [2]int{798, -214}[code&1], 11)
	return out
}

func (b *band) update(delta, weight, limit int) {
	b.logStep = min(limit<<11, max(0, (b.logStep*127>>7)+weight))
	b.step = (linear[b.logStep>>6&31] << (b.logStep >> 11) >> (limit - 1)) << 2

	// G.722 §6.2: pole updates use the sign of the partial reconstruction.
	r := sat(b.estimate + delta)
	sign := b.zero+delta < 0
	correction := sat(4 * b.a1)
	gain := 192
	if sign == b.sign1 {
		correction = sat(-correction)
	} else {
		gain = -gain
	}
	trend := 128
	if sign != b.sign2 {
		trend = -trend
	}
	b.a2 = min(12288, max(-12288, (127*b.a2>>7)+(correction>>7)+trend))
	bound := 15360 - b.a2
	b.a1 = min(bound, max(-bound, (255*b.a1>>8)+gain))
	b.sign1, b.sign2 = sign, b.sign1
	pole := sat((b.a1 * sat(2*r) >> 15) + (b.a2 * sat(2*b.previous) >> 15))
	b.previous = r

	// Update the zero section from the old differences, then predict
	// the next sample using the new history and coefficients.
	sum := 0
	for i := 5; i >= 0; i-- {
		w := b.b[i] * 255 >> 8
		if delta != 0 {
			if (delta < 0) == (b.diff[i] < 0) {
				w += 128
			} else {
				w -= 128
			}
		}
		b.b[i] = sat(w)
		if i == 0 {
			b.diff[i] = delta
		} else {
			b.diff[i] = b.diff[i-1]
		}
		sum += b.b[i] * sat(2*b.diff[i]) >> 15
	}
	b.zero = sat(sum)
	b.estimate = sat(pole + b.zero)
}
