// Package g726 implements ITU-T G.726 ADPCM for 8 kHz signed 16-bit PCM.
// Each direction of a call needs its own encoder and decoder.
package g726

import (
	"errors"
	"math/bits"

	"baudtone/internal/adpcm"
)

// G.726 Tables 7–14, FUNCTW and FUNCTF. Only the positive half of
// each quantizer is stored; negative codewords are complemented.
type quantizer struct {
	threshold, level, weight, speed []int
}

var modes = [...]quantizer{
	2: {
		[]int{261}, []int{116, 365},
		[]int{-22, 439}, []int{0, 7},
	},
	3: {
		[]int{8, 218, 331}, []int{-2048, 135, 273, 373},
		[]int{-4, 30, 137, 582}, []int{0, 1, 2, 7},
	},
	4: {
		[]int{-124, 80, 178, 246, 300, 349, 400}, []int{-2048, 4, 135, 213, 273, 323, 373, 425},
		[]int{-12, 18, 41, 64, 112, 198, 355, 1122}, []int{0, 0, 0, 1, 1, 1, 3, 7},
	},
	5: {
		[]int{-122, -16, 68, 139, 198, 250, 298, 339, 378, 413, 445, 475, 502, 528, 553},
		[]int{-2048, -66, 28, 104, 169, 224, 274, 318, 358, 395, 429, 459, 488, 514, 539, 566},
		[]int{14, 14, 24, 39, 40, 41, 58, 100, 141, 179, 219, 280, 358, 440, 529, 696},
		[]int{0, 0, 0, 0, 0, 1, 1, 1, 1, 1, 2, 3, 4, 5, 6, 6},
	},
}

// Encoder produces RFC 3551 packets by default. Set AAL2 for MSB-first packing.
type Encoder struct {
	state
	AAL2 bool
}

// Decoder accepts RFC 3551 packets by default. Set AAL2 for MSB-first packing.
type Decoder struct {
	state
	AAL2 bool
}

// NewEncoder accepts 16000, 24000, 32000 or 40000 bit/s.
func NewEncoder(rate int) (*Encoder, error) {
	s, err := initial(rate)
	if err != nil {
		return nil, err
	}
	return &Encoder{state: s}, nil
}

// NewDecoder accepts the same bit rates as NewEncoder.
func NewDecoder(rate int) (*Decoder, error) {
	s, err := initial(rate)
	if err != nil {
		return nil, err
	}
	return &Decoder{state: s}, nil
}

// Encode appends a packet. The samples must fill a whole number of octets.
func (e *Encoder) Encode(dst []byte, pcm []int16) ([]byte, error) {
	return adpcm.Pack(dst, len(pcm), e.width, e.AAL2, func(i int) byte { return e.EncodeSample(pcm[i]) })
}

// Decode appends PCM. Incomplete final codewords are rejected before decoding.
func (d *Decoder) Decode(dst []int16, packet []byte) ([]int16, error) {
	err := adpcm.Unpack(packet, d.width, d.AAL2, func(word byte) { dst = append(dst, d.DecodeSample(word)) })
	return dst, err
}

// EncodeSample returns one right-aligned, unpacked codeword.
func (e *Encoder) EncodeSample(pcm int16) byte {
	diff := int(pcm)>>2 - e.prediction
	mag := abs(diff)
	exp := max(0, bits.Len(uint(mag))-1)
	logMag := exp<<7 | (mag<<7>>exp)&127
	normalized := logMag - e.scale()>>2
	index := 0
	for _, threshold := range e.q.threshold {
		if normalized < threshold {
			break
		}
		index++
	}
	// Only the two-bit mode has an even number of quantizer levels.
	if diff < 0 || index == 0 && e.width != 2 {
		index = e.mask - index
	}
	e.reconstruct(index)
	return byte(index)
}

// DecodeSample consumes one right-aligned codeword, ignoring unused high bits.
func (d *Decoder) DecodeSample(word byte) int16 {
	return d.reconstruct(int(word) & d.mask)
}

type state struct {
	q                                      *quantizer
	width, mask                            int
	fast, slow, shortMean, longMean, adapt int
	prediction, zero                       int
	a                                      [2]int
	b                                      [6]int
	signal                                 [2]sample
	diff                                   [6]sample
	partial                                [2]bool
	tone                                   bool
}

func initial(rate int) (state, error) {
	if rate < 16000 || rate > 40000 || rate%8000 != 0 {
		return state{}, errors.New("g726: unsupported bit rate")
	}
	width := rate / 8000
	s := state{q: &modes[width], width: width, mask: 1<<width - 1, fast: 544, slow: 544 << 6}
	for i := range s.signal {
		s.signal[i] = floating(0, false)
	}
	for i := range s.diff {
		s.diff[i] = floating(0, false)
	}
	return s, nil
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// Predictor histories use the recommendation's 11-bit floating point
// representation. In particular, negative zero retains the sign of DQ.
type sample struct {
	negative           bool
	exponent, mantissa int
}

func floating(mag int, negative bool) sample {
	exp := bits.Len(uint(mag))
	return sample{negative, exp, max(32, mag<<6>>exp)}
}

func (x sample) product(coef int) int {
	c := floating(abs(coef>>2)&8191, coef < 0)
	mant := (x.mantissa*c.mantissa + 48) >> 4
	// The intermediate product can exceed 32 bits on loud inputs.
	v := int(uint64(mant)<<(x.exponent+c.exponent)>>19) & 32767
	if c.negative != x.negative {
		return -v
	}
	return v
}

func (s *state) scale() int {
	base := s.slow >> 6
	// MIX truncates toward zero for both signs.
	return base + (s.fast-base)*min(s.adapt>>2, 64)/64
}

// Both sides reconstruct the quantized difference and use that value,
// never the source PCM, to adapt their predictors and scale factors.
func (s *state) reconstruct(word int) int16 {
	y := s.scale()
	negative := word > s.mask/2
	if negative {
		word = s.mask - word
	}
	logMag := s.q.level[word] + (y >> 2)
	mag := 0
	if logMag >= 0 {
		mag = (128 + logMag&127) << (logMag >> 7) >> 7
	}
	dq := mag
	if negative {
		dq = -dq
	}
	sr := int(int16(s.prediction + dq))

	// TRANS: a large change after a partial-band tone resets the filter.
	limit := 9
	if s.width == 5 {
		limit = 10
	}
	exponent := s.slow >> 15
	threshold := (32 + ((s.slow >> 10) & 31)) << exponent
	if exponent >= limit {
		threshold = 31 << limit
	}
	transition := s.tone && mag > threshold*3/4
	s.updateFilter(floating(mag, negative), sr, int(int16(s.zero+dq)), transition)
	s.tone = !transition && s.a[1] < -11776

	s.fast = min(5120, max(544, y+((s.q.weight[word]<<5-y)>>5)))
	s.slow += s.fast + (-s.slow >> 6)
	f := s.q.speed[word]
	s.shortMean += (f<<9 - s.shortMean) >> 5
	s.longMean += (f<<11 - s.longMean) >> 7
	target := 512
	if y >= 1536 && !s.tone && abs(4*s.shortMean-s.longMean) < s.longMean>>3 {
		target = 0
	}
	s.adapt += (target - s.adapt) >> 4
	if transition {
		s.adapt = 256
	}
	return int16(sr << 2)
}

func polarity(a, b bool) int {
	if a == b {
		return 1
	}
	return -1
}

func (s *state) updateFilter(dq sample, sr, partial int, reset bool) {
	sign := partial < 0
	if reset {
		s.a = [2]int{}
		s.b = [6]int{}
	} else {
		// UPA2 precedes UPA1: the new second pole bounds the first.
		a1, a2 := s.a[0], s.a[1]
		a2 -= a2 >> 7
		a1 -= a1 >> 8
		if partial != 0 {
			p := polarity(sign, s.partial[0])
			a2 += 128*polarity(sign, s.partial[1]) + (-p * min(8191, max(-8191, s.a[0])) >> 5)
			a1 += 192 * p
		}
		s.a[1] = min(12288, max(-12288, a2))
		bound := 15360 - s.a[1]
		s.a[0] = min(bound, max(-bound, a1))
		leak := 8
		if s.width == 5 {
			leak = 9
		}
		for i, b := range s.b {
			b -= b >> leak
			if dq.exponent != 0 {
				b += 128 * polarity(dq.negative, s.diff[i].negative)
			}
			s.b[i] = int(int16(b))
		}
	}
	s.partial = [2]bool{sign, s.partial[0]}
	s.signal = [2]sample{floating(abs(sr)&32767, sr < 0), s.signal[0]}
	copy(s.diff[1:], s.diff[:])
	s.diff[0] = dq
	sum := 0
	for i, x := range s.diff {
		sum += x.product(s.b[i])
	}
	s.zero = int(int16(sum)) >> 1
	for i, x := range s.signal {
		sum += x.product(s.a[i])
	}
	s.prediction = int(int16(sum)) >> 1
}
