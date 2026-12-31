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
)

func TestSpanDSPRelay(t *testing.T) {
	for _, role := range []string{"send", "receive"} {
		for version := range 2 {
			t.Run(role+"/"+strconv.Itoa(version), func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "span.tiff")
				pages := []Page{testPage(true), testPage(true)}
				pages[1].Pixels = pages[1].Pixels[:55*Stride]
				cfg := Config{DisableECM: version == 1}
				var s *Session
				if role == "send" {
					if err := WriteTIFF(path, pages); err != nil {
						t.Fatal(err)
					}
					s, _ = cfg.NewReceiver()
				} else {
					s, _ = cfg.NewSender(pages)
				}
				term, err := s.T38(version)
				if err != nil {
					t.Fatal(err)
				}
				cmd := exec.Command("python3", "../tests/fax.py", role, path, strconv.Itoa(version))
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
				var b [2048]byte
				pad := 0
				for tick := 0; tick < 6000 && pad < 120; tick++ {
					prev := s.state
					ifp := term.Tick()
					binary.BigEndian.PutUint16(b[:], uint16(len(ifp)))
					copy(b[2:], ifp)
					if _, err = in.Write(b[:len(ifp)+2]); err != nil {
						t.Fatal(err)
					}
					for {
						if _, err = io.ReadFull(out, b[:2]); err != nil {
							t.Fatal(err)
						}
						n := int(binary.BigEndian.Uint16(b[:]))
						if n == 0 {
							break
						}
						if _, err = io.ReadFull(out, b[:n]); err != nil {
							t.Fatal(err)
						}
						if err = term.ReceiveIFP(b[:n], 0); err != nil {
							t.Fatalf("%x: %v", b[:n], err)
						}
					}
					if prev != s.state {
						t.Logf("%.2fs %d -> %d %+v", float64(tick)/50, prev, s.state, s.stats)
					}
					if s.Done() {
						pad++
					}
				}
				in.Close()
				if err = cmd.Wait(); err != nil || !s.Done() || s.Err() != nil || s.stats.Pages != 2 || s.stats.ECM == cfg.DisableECM {
					t.Fatalf("SpanDSP %v, Go %v phase %d %+v", err, s.Err(), s.state, s.stats)
				}
				got := s.Pages()
				if role == "receive" {
					got, err = ReadTIFF(path)
				}
				if err != nil || len(got) != 2 {
					t.Fatalf("read %d pages: %v", len(got), err)
				}
				for i, p := range got {
					if !bytes.Equal(p.Pixels, pages[i].Pixels) {
						t.Fatalf("page %d mismatch", i)
					}
				}
			})
		}
	}
}
