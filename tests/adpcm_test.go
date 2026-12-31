//go:build interop

package tests

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"math/rand"
	"os"
	"os/exec"
	"strconv"
	"testing"

	"baudtone/codec/g722"
	"baudtone/codec/g726"
)

func TestADPCMSpanDSP(t *testing.T) {
	for _, rate := range []int{16000, 24000, 32000, 40000, 48000, 56000, 64000} {
		for _, option := range []int{1, 2} {
			t.Run(fmt.Sprintf("%d/%d", rate, option), func(t *testing.T) {
				checkADPCM(t, rate, option)
			})
		}
	}
}

func checkADPCM(t *testing.T, rate, option int) {
	// Silence, tones, a level transition, and a wide range of prediction errors.
	pcm := make([]int16, 16384)
	rng := rand.New(rand.NewSource(726))
	for i := 256; i < len(pcm); i++ {
		switch {
		case i < 4096:
			pcm[i] = int16(12000 * math.Sin(float64(i)*2*math.Pi*1800/8000))
		case i < 8192:
			pcm[i] = int16(rng.Intn(4000) - 2000)
		default:
			pcm[i] = int16(rng.Uint32())
		}
	}
	var packet []byte
	var decoded []int16
	var err error
	codec := "g726"
	if rate <= 40000 {
		enc, _ := g726.NewEncoder(rate)
		dec, _ := g726.NewDecoder(rate)
		enc.AAL2, dec.AAL2 = option == 1, option == 1
		packet, err = enc.Encode(nil, pcm)
		if err == nil {
			decoded, err = dec.Decode(nil, packet)
		}
	} else {
		codec = "g722"
		enc, _ := g722.NewEncoder(rate)
		dec, _ := g722.NewDecoder(rate)
		if option == 1 {
			for _, x := range pcm {
				c := enc.EncodeLow(x)
				packet = append(packet, c)
				decoded = append(decoded, dec.DecodeLow(c))
			}
		} else {
			packet, err = enc.Encode(nil, pcm)
			if err == nil {
				decoded, err = dec.Decode(nil, packet)
			}
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", "adpcm.py", codec, strconv.Itoa(rate), strconv.Itoa(option))
	var input bytes.Buffer
	if err := binary.Write(&input, binary.NativeEndian, pcm); err != nil {
		t.Fatal(err)
	}
	cmd.Stdin = &input
	cmd.Stderr = os.Stderr
	ref, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != len(pcm) || len(ref) != len(packet)+2*len(pcm) {
		t.Fatalf("sizes: %d bytes, %d samples, reference %d bytes", len(packet), len(decoded), len(ref))
	}
	for i, v := range packet {
		if v != ref[i] {
			t.Errorf("encoded byte %d: got %02x want %02x", i, v, ref[i])
			break
		}
	}
	for i, v := range decoded {
		if want := int16(binary.NativeEndian.Uint16(ref[len(packet)+2*i:])); v != want {
			t.Errorf("decoded sample %d: got %d want %d", i, v, want)
			break
		}
	}
}
