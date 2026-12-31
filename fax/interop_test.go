//go:build interop

package fax

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"baudtone/codec/g711"
)

func TestSpanDSP(t *testing.T) {
	for _, role := range []string{"send", "receive"} {
		for _, m := range modes {
			rate := m.rate
			name := role + "/" + strconv.Itoa(rate)
			if m.mod == V17 {
				name += "-V17"
			}
			t.Run(name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "span.tif")
				src := []Page{testPage(true), testPage(true)}
				src[1].Pixels = src[1].Pixels[:74*Stride]
				cfg := Config{MaxBitRate: rate, DisableV17: m.mod != V17, OneDimensional: rate == 4800, DisableECM: rate == 2400}
				var s *Session
				if role == "send" {
					if err := WriteTIFF(path, src); err != nil {
						t.Fatal(err)
					}
					// DIS advertises families. Interrupt SpanDSP's TCF
					// until the desired rate and modulation are selected.
					if m.mod == V17 {
						cfg.MaxBitRate = 14400
					} else if rate == 7200 {
						cfg.MaxBitRate = 9600
					}
					s, _ = cfg.NewReceiver()
				} else {
					s, _ = cfg.NewSender(src)
				}
				cmd := exec.Command("python3", "../tests/fax.py", role, path)
				cmd.Stderr = os.Stderr
				in, err := cmd.StdinPipe()
				if err != nil {
					t.Fatal(err)
				}
				out, err := cmd.StdoutPipe()
				if err != nil {
					t.Fatal(err)
				}
				if err = cmd.Start(); err != nil {
					t.Fatal(err)
				}
				defer in.Close()
				var buf [320]byte
				var pcm [160]int16
				pad := 0
				damaged := false
				for tick := 0; tick < 6000 && pad < 100; tick++ {
					prev := s.state
					s.Transmit(pcm[:])
					if role == "receive" && rate == 9600 && !damaged && s.state == sendPage && s.ecm.sent == 3 && s.ecm.pos > 500 {
						for j := 20; j < 60; j++ {
							pcm[j] = -pcm[j]
						}
						damaged = true
					}
					for i, v := range pcm {
						binary.NativeEndian.PutUint16(buf[i*2:], uint16(g711.DecodeA(g711.EncodeA(v))))
					}
					if _, err = in.Write(buf[:]); err != nil {
						t.Fatal(err)
					}
					if _, err = io.ReadFull(out, buf[:]); err != nil {
						t.Fatal(err)
					}
					for i := range pcm {
						pcm[i] = g711.DecodeMu(g711.EncodeMu(int16(binary.NativeEndian.Uint16(buf[2*i:]))))
					}
					if role == "send" && s.state == readTCF && s.stats.BitRate > rate && s.nbits > 2*s.stats.BitRate/3 && s.nbits < 5*s.stats.BitRate/6 {
						for j := 20; j < 60; j++ {
							pcm[j] = -pcm[j]
						}
					}
					if role == "send" && rate == 9600 && !damaged && s.state == readPage && s.ecm.length[1] > 0 {
						for j := 80; j < 120; j++ {
							pcm[j] = -pcm[j]
						}
						damaged = true
					}
					s.Receive(pcm[:])
					if prev != s.state {
						t.Logf("%.2fs phase %d -> %d, %d bits, %d rows", float64(tick)/50, prev, s.state, s.nbits, s.image.page.Height())
					}
					if s.Done() {
						pad++
					}
				}
				in.Close()
				if err := cmd.Wait(); err != nil || !s.Done() || s.Err() != nil || s.Stats().BitRate != rate || s.Stats().Modulation != m.mod || s.Stats().ECM == cfg.DisableECM {
					t.Fatalf("SpanDSP %v, Go phase %d, %v, %+v", err, s.state, s.Err(), s.Stats())
				}
				if role == "receive" && rate == 9600 && (!damaged || s.Stats().RetransmittedFrames != 1) {
					t.Fatalf("expected selective retransmission: %+v", s.Stats())
				}
				if role == "send" && rate == 9600 && (!damaged || s.Stats().Retries != 1) {
					t.Fatalf("expected partial page request: %+v", s.Stats())
				}
				want := map[int]Encoding{2400: MR, 4800: MH, 7200: MMR, 9600: MMR, 12000: MMR, 14400: MMR}
				if s.Stats().Encoding != want[rate] {
					t.Fatalf("unexpected coding: %+v", s.Stats())
				}
				got := s.Pages()
				if role == "receive" {
					got, err = ReadTIFF(path)
					if err != nil {
						t.Fatal(err)
					}
				}
				if len(got) != len(src) {
					t.Fatalf("received %d pages", len(got))
				}
				for i, p := range got {
					if !bytes.Equal(p.Pixels, src[i].Pixels) {
						t.Fatalf("page %d mismatch: %d rows", i, p.Height())
					}
				}
			})
		}
	}
}
