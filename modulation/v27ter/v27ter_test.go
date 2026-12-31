package v27ter_test

import (
	"bytes"
	"math/rand"
	"testing"

	"baudtone/codec/g711"
	"baudtone/modulation/v27ter"
)

func TestBursts(t *testing.T) {
	for _, rate := range []int{2400, 4800} {
		tx, rx := v27ter.NewTransmitter(rate), v27ter.NewReceiver(rate)
		src := make([]byte, 24000)
		rand.New(rand.NewSource(27)).Read(src)
		for i := range src {
			src[i] &= 1
		}
		n := 0
		get := func() byte {
			if n == len(src) {
				return 1
			}
			n++
			return src[n-1]
		}
		var got []byte
		put := func(b byte) { got = append(got, b) }
		for range 8000 * (2 + len(src)/rate) {
			rx.Push(g711.DecodeA(g711.EncodeA(tx.Next(get))), put)
		}
		if len(got) < len(src) || !bytes.Equal(src, got[:len(src)]) {
			t.Fatalf("%d: got %d bits: %v vs %v", rate, len(got), got[:min(32, len(got))], src[:32])
		}
	}
}
