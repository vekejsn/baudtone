package v42bis_test

import (
	"bytes"
	"math/rand"
	"testing"

	"baudtone/v42bis"
)

func TestStreamingCodec(t *testing.T) {
	r := rand.New(rand.NewSource(4))
	random := make([]byte, 9000)
	r.Read(random)
	repeat := bytes.Repeat([]byte("abcabc\x00\xff"), 4000)
	src := bytes.Join([][]byte{random, repeat, random, repeat, random}, nil)
	var e v42bis.Encoder
	var d v42bis.Decoder
	// Reuse a negotiated size, then grow and shrink across calls.
	for _, size := range []int{512, 512, 1024, 2048, 512} {
		if e.Reset(size, 32) != nil || d.Reset(size, 32) != nil {
			t.Fatal("reset failed")
		}
		var wire, got []byte
		for i := 0; i < len(src); {
			end := min(i+1+r.Intn(167), len(src))
			wire = e.Encode(wire, src[i:end], end == len(src) || r.Intn(4) == 0)
			i = end
		}
		if len(wire) >= len(src)/2 {
			t.Fatalf("unexpected expansion: %d", len(wire))
		}
		for i := range wire {
			var err error
			got, err = d.Decode(got, wire[i:i+1])
			if err != nil {
				t.Fatalf("size %d byte %d: %v", size, i, err)
			}
		}
		if !bytes.Equal(got, src) {
			t.Fatalf("size %d: decoded %d of %d", size, len(got), len(src))
		}
	}
}

func TestBadCodes(t *testing.T) {
	for _, wire := range [][]byte{{0, 3}, {0, 0, 2, 0}, {0, 0, 255, 1}} {
		var d v42bis.Decoder
		d.Reset(512, 6)
		if _, err := d.Decode(nil, wire); err != v42bis.ErrData {
			t.Fatalf("accepted %x", wire)
		}
	}
}
