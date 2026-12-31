package tests

import (
	"encoding/hex"
	"slices"
	"strconv"
	"testing"

	"baudtone/codec/g722"
	"baudtone/codec/g726"
)

// SpanDSP 3.1.1, linear input, right-packed codewords. Check the same
// continuous stream in two packets with a rejected packet between them.
func TestADPCMStream(t *testing.T) {
	pcm := make([]int16, 64)
	for i := range pcm {
		pcm[i] = int16(i*3989%22001 - 11000)
	}
	for _, tc := range []struct {
		rate   int
		packet string
		tail   []int16
	}{
		{16000, "6aa5564af9d4433e35903f09244332f9", []int16{-11876, 176, -3048, 4808, 9988, -11928, -9892, -4484}},
		{24000, "24b791dc4667ab7fcd7f44ff9aff88f7353f11ef677eb2de", []int16{-5204, -5164, 1884, 4956, 9596, -8660, -6296, -2188}},
		{32000, "887877887a57ec3195ee41d71f31eafe741d1fa3ee3fd7ff31fafd731d2fa3de", []int16{-8536, -2196, -640, 5236, 8396, -9880, -6084, -1984}},
		{40000, "10c2f71e84f1bd67f9388bee2e10bb9f18453bff885d318aa29e7fc4ee1826cdafbf61960893e6d7", []int16{-7564, -3268, 404, 4608, 8100, -9964, -6144, -1880}},
		{48000, "4b888448182e2eb1b4e642bc4ac1bfc4d2da0bf12a06f7d2", []int16{-2873, -5138, -264, 6720, 6455, -5792, -9016, -2373}},
		{56000, "16214408110a2f5d8465cbb424bc9545de9bb868db97c4b7c2c87dd3", []int16{-2261, -4515, -220, 6157, 6079, -5389, -8388, -2351}},
		{64000, "2c8420842184852fbb112cb6992c12bd2a16f2bd122eb5da2f13be2b1973bfd3", []int16{-2533, -4679, -397, 5849, 5924, -5200, -8123, -2342}},
	} {
		t.Run(strconv.Itoa(tc.rate), func(t *testing.T) {
			var encode func([]byte, []int16) ([]byte, error)
			var decode func([]int16, []byte) ([]int16, error)
			if tc.rate <= 40000 {
				e, _ := g726.NewEncoder(tc.rate)
				d, _ := g726.NewDecoder(tc.rate)
				encode, decode = e.Encode, d.Decode
			} else {
				e, _ := g722.NewEncoder(tc.rate)
				d, _ := g722.NewDecoder(tc.rate)
				encode, decode = e.Encode, d.Decode
			}
			packet, err := encode(nil, pcm[:32])
			if err != nil {
				t.Fatal(err)
			}
			mid := len(packet)
			out, err := decode(nil, packet)
			if err != nil {
				t.Fatal(err)
			}
			if got, err := encode(packet, pcm[32:63]); err == nil || len(got) != mid {
				t.Fatal("accepted incomplete PCM block")
			}
			if 8%(tc.rate/8000) != 0 {
				if got, err := decode(out, packet[:mid-1]); err == nil || len(got) != len(out) {
					t.Fatal("accepted truncated codeword")
				}
			}
			packet, err = encode(packet, pcm[32:])
			if err != nil || hex.EncodeToString(packet) != tc.packet {
				t.Fatalf("encoded %x: %v", packet, err)
			}
			out, err = decode(out, packet[mid:])
			if err != nil || len(out) != len(pcm) || !slices.Equal(out[56:], tc.tail) {
				t.Fatalf("decoded %v: %v", out, err)
			}
		})
	}
}
