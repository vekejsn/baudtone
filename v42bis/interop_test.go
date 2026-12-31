//go:build interop

package v42bis_test

import (
	"bytes"
	"math/rand"
	"os"
	"os/exec"
	"strconv"
	"testing"

	"baudtone/v42bis"
)

func TestSpanDSP(t *testing.T) {
	random := make([]byte, 6000)
	rand.New(rand.NewSource(42)).Read(random)
	text := bytes.Repeat([]byte("modem connection \x00\xff dictionary test\r\n"), 750)
	for _, p := range [][2]int{{512, 6}, {2048, 32}} {
		codes, length := p[0], p[1]
		span := func(t *testing.T, action string, src []byte) []byte {
			t.Helper()
			cmd := exec.Command("python3", "../tests/codec.py", action, strconv.Itoa(codes), strconv.Itoa(length))
			cmd.Stdin = bytes.NewReader(src)
			cmd.Stderr = os.Stderr
			data, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			return data
		}
		for name, src := range map[string][]byte{"text": text, "binary": random, "mixed": bytes.Join([][]byte{text, random, text}, nil)} {
			t.Run(strconv.Itoa(codes)+"/"+name, func(t *testing.T) {
				check := func(label string, got []byte) {
					if !bytes.Equal(src, got) {
						i := 0
						for i < min(len(src), len(got)) && got[i] == src[i] {
							i++
						}
						t.Errorf("%s: first mismatch at %d, received %d of %d", label, i, len(got), len(src))
					}
				}
				var enc v42bis.Encoder
				var dec v42bis.Decoder
				enc.Reset(codes, length)
				dec.Reset(codes, length)
				var encoded []byte
				for i := 0; i < len(src); i += 256 {
					encoded = enc.Encode(encoded, src[i:min(i+256, len(src))], true)
				}
				check("Go to SpanDSP", span(t, "decompress", encoded))
				in := span(t, "compress", src)
				if name == "text" && (len(in) >= len(src) || len(encoded) >= len(src)) {
					t.Fatal("expected compressed text in both directions")
				}
				got, err := dec.Decode(nil, in)
				if err != nil {
					t.Error(err)
				}
				check("SpanDSP to Go", got)
			})
		}
	}
}
