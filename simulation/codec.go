package simulation

import (
	"errors"

	"baudtone/codec/g711"
	"baudtone/codec/g722"
	"baudtone/codec/g726"
)

type Codec uint8

const (
	Linear Codec = iota
	PCMA
	PCMU
	G726_16
	G726_24
	G726_32
	G726_40
	G722_48
	G722_56
	G722_64
)

var codecNames = [...]string{
	"linear", "pcma", "pcmu",
	"g726-16", "g726-24", "g726-32", "g726-40",
	"g722-48", "g722-56", "g722-64",
}

func (c Codec) String() string {
	if int(c) >= len(codecNames) {
		return "unknown"
	}
	return codecNames[c]
}

// ParseCodec accepts the names used by the CLI. The unqualified names
// g726 and g722 select 32 and 64 kbit/s, respectively.
func ParseCodec(name string) (Codec, error) {
	switch name {
	case "g726":
		return G726_32, nil
	case "g722":
		return G722_64, nil
	}
	for c, s := range codecNames {
		if name == s {
			return Codec(c), nil
		}
	}
	return Linear, errors.New("simulation: unknown codec")
}

// Each path has its own predictor histories. A Process block boundary is
// neither a codec reset nor an implicit packet boundary.
func (c Codec) newChannel(sampleRate int) (func(int16) int16, error) {
	switch c {
	case Linear:
		return nil, nil
	case PCMA:
		return func(x int16) int16 { return g711.DecodeA(g711.EncodeA(x)) }, nil
	case PCMU:
		return func(x int16) int16 { return g711.DecodeMu(g711.EncodeMu(x)) }, nil
	case G726_16, G726_24, G726_32, G726_40:
		if sampleRate != 8000 {
			return nil, errors.New("simulation: G.726 requires 8000 Hz PCM")
		}
		rate := 16000 + 8000*int(c-G726_16)
		enc, _ := g726.NewEncoder(rate)
		dec, _ := g726.NewDecoder(rate)
		return func(x int16) int16 { return dec.DecodeSample(enc.EncodeSample(x)) }, nil
	case G722_48, G722_56, G722_64:
		if sampleRate != 8000 && sampleRate != 16000 {
			return nil, errors.New("simulation: G.722 requires 8000 or 16000 Hz PCM")
		}
		rate := 48000 + 8000*int(c-G722_48)
		enc, _ := g722.NewEncoder(rate)
		dec, _ := g722.NewDecoder(rate)
		if sampleRate == 8000 {
			return func(x int16) int16 { return dec.DecodeLow(enc.EncodeLow(x)) }, nil
		}
		// One sample of buffering lets the QMF process pairs even when
		// the caller supplies an odd number of samples in a block.
		var first, second int16
		var pending bool
		return func(x int16) int16 {
			pending = !pending
			if pending {
				first = x
				return second
			}
			y, z := dec.DecodePair(enc.EncodePair(first, x))
			second = z
			return y
		}, nil
	default:
		return nil, errors.New("simulation: unknown codec")
	}
}
