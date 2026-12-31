package fax

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"math/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/codec/g711"
	"baudtone/simulation"
)

func testPage(fine bool) Page {
	p := Page{Pixels: make([]byte, Stride*120), Fine: fine}
	for y := 1; y < p.Height(); y++ {
		for x := 0; x < Width; x++ {
			if y == 1 || y == 2 && x%2 == 0 || y > 2 && (x+y)%229 < y {
				p.Pixels[y*Stride+x/8] |= 128 >> (x % 8)
			}
		}
	}
	return p
}

func TestLine(t *testing.T) {
	for _, m := range modes {
		rate := m.rate
		pages := []Page{testPage(true), testPage(false)}
		s, err := (Config{MaxBitRate: rate, DisableV17: m.mod != V17}).NewSender(pages)
		if err != nil {
			t.Fatal(err)
		}
		r := NewReceiver()
		line, err := simulation.NewLine(simulation.Config{SNR: 32, ClockDriftPPM: 40, Delay: 30 * time.Millisecond, FrequencyShift: 1, Codec: simulation.PCMA})
		if err != nil {
			t.Fatal(err)
		}
		var a, b [160]int16
		for range 6000 {
			s.Transmit(a[:])
			r.Transmit(b[:])
			line.Process(a[:], b[:])
			s.Receive(a[:])
			r.Receive(b[:])
			if s.Err() != nil || r.Err() != nil || s.Done() && r.Done() {
				break
			}
		}
		if s.Err() != nil || r.Err() != nil || !s.Done() || !r.Done() || r.Stats().Pages != 2 || r.Stats().BitRate != rate {
			t.Errorf("%d: tx phase %d %+v %v, rx phase %d %+v %v", rate, s.state, s.Stats(), s.Err(), r.state, r.Stats(), r.Err())
			continue
		}
		for i, p := range r.Pages() {
			if p.Fine != pages[i].Fine || !bytes.Equal(p.Pixels, pages[i].Pixels) {
				t.Errorf("%d page %d", rate, i)
			}
		}
	}
}

func TestDocument(t *testing.T) {
	pages := []Page{testPage(true), testPage(false)}
	path := filepath.Join(t.TempDir(), "fax.tif")
	if err := WriteTIFF(path, pages); err != nil {
		t.Fatal(err)
	}
	got, err := ReadTIFF(path)
	if err != nil || len(got) != len(pages) {
		t.Fatalf("read: %d %v", len(got), err)
	}
	for i, p := range pages {
		if !bytes.Equal(p.Pixels, got[i].Pixels) || p.Fine != got[i].Fine {
			t.Fatalf("page %d", i)
		}
	}
}

func TestTIFFPolarity(t *testing.T) {
	// One zero-valued scanline, encoded as Group 3 (EOL, makeup 1728,
	// terminating 0, EOL) or Group 4 (vertical 0, EOFB).
	for _, tc := range []struct {
		compression uint32
		bits        string
	}{
		{3, eol + "010011011" + "00110101" + eol},
		{4, "1" + eol + eol},
	} {
		for _, blackIsZero := range []uint32{0, 1} {
			var data bytes.Buffer
			if err := writeTIFF(&data, []Page{{Pixels: make([]byte, Stride)}}); err != nil {
				t.Fatal(err)
			}
			b := data.Bytes()
			order := binary.LittleEndian
			for j := 10; j < 10+12*int(order.Uint16(b[8:])); j += 12 {
				switch order.Uint16(b[j:]) {
				case 259:
					order.PutUint32(b[j+8:], tc.compression)
				case 262:
					order.PutUint32(b[j+8:], blackIsZero)
				case 279:
					order.PutUint32(b[j+8:], uint32((len(tc.bits)+7)/8))
				}
			}
			for i := range tc.bits {
				b[len(b)-Stride+i/8] |= (tc.bits[i] - '0') << (7 - i%8)
			}
			path := filepath.Join(t.TempDir(), "one.tif")
			if err := os.WriteFile(path, b, 0600); err != nil {
				t.Fatal(err)
			}
			got, err := ReadTIFF(path)
			if err != nil || len(got) != 1 || !bytes.Equal(got[0].Pixels, bytes.Repeat([]byte{byte(blackIsZero) * 255}, Stride)) {
				t.Fatalf("compression %d BlackIsZero=%d: %v", tc.compression, blackIsZero, err)
			}
		}
	}
}

func TestInvalidDocument(t *testing.T) {
	for _, pages := range [][]Page{nil, {{}}, {{Pixels: make([]byte, Stride-1)}}, {{Pixels: make([]byte, Stride*(maxRows+1))}}} {
		if _, err := NewSender(pages); err != ErrDocument {
			t.Fatalf("invalid raster accepted: %v", err)
		}
	}
	var buf bytes.Buffer
	if err := writeTIFF(&buf, []Page{testPage(false)}); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	// Point the next directory back at the first page.
	end := 10 + 12*int(binary.LittleEndian.Uint16(data[8:]))
	binary.LittleEndian.PutUint32(data[end:], 8)
	path := filepath.Join(t.TempDir(), "bad.tif")
	for _, n := range []int{7, end, len(data) - 1, len(data)} {
		if err := os.WriteFile(path, data[:n], 0600); err != nil {
			t.Fatal(err)
		}
		if pages, err := ReadTIFF(path); err == nil || len(pages) > 0 {
			t.Fatalf("accepted damaged document of %d bytes", n)
		}
	}
}

func TestPageDSPAllocations(t *testing.T) {
	p := Page{Pixels: make([]byte, Stride*64)}
	rand.New(rand.NewSource(42)).Read(p.Pixels)
	for _, m := range modes {
		rate := m.rate
		a, _ := NewSender([]Page{p})
		b := NewReceiver()
		for _, s := range []*Session{a, b} {
			s.stats = Stats{BitRate: rate, Modulation: m.mod, ECM: true, Encoding: MMR}
			s.ecm.reset(false)
		}
		a.enter(sendPage)
		b.enter(readPage)
		var pcm [160]int16
		process := func() { a.Transmit(pcm[:]); b.Receive(pcm[:]) }
		for range 120 {
			process()
		}
		if n := testing.AllocsPerRun(200, process); n != 0 || b.ecm.length[2] == 0 {
			t.Fatalf("%d: %.2f allocations/block, frame 2 length %d", rate, n, b.ecm.length[2])
		}
	}
}

type cancelledListener struct{}

func (cancelledListener) AcceptAudio(ctx context.Context) (bt.Audio, error) { return nil, ctx.Err() }

func TestCancelledReceive(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	path := filepath.Join(t.TempDir(), "out.tif")
	if err := Receive(ctx, cancelledListener{}, path); err != context.Canceled {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("cancelled call left a file")
	}
	if err := os.WriteFile(path, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := Receive(ctx, cancelledListener{}, path); !errors.Is(err, os.ErrExist) {
		t.Fatal(err)
	}
}

func TestRetry(t *testing.T) {
	for _, tc := range []struct {
		lost              phase
		mixed, disableECM bool
	}{
		{lost: sendTCF},
		{lost: waitCFR},
		{lost: waitMCF},
		{lost: waitMCF, mixed: true},
		{lost: waitMCF, mixed: true, disableECM: true},
	} {
		pages := []Page{testPage(true), testPage(!tc.mixed)}
		a, _ := (Config{DisableECM: tc.disableECM}).NewSender(pages)
		b := NewReceiver()
		var x, y [160]int16
		for range 4000 {
			a.Transmit(x[:])
			b.Transmit(y[:])
			if a.stats.Retries == 0 && a.state == tc.lost {
				if tc.lost == sendTCF {
					clear(x[:])
				} else {
					clear(y[:])
				}
			}
			a.Receive(y[:])
			b.Receive(x[:])
			if a.Err() != nil || b.Err() != nil || a.Done() && b.Done() {
				break
			}
		}
		if !a.Done() || !b.Done() || a.Err() != nil || b.Err() != nil || a.stats.Retries != 1 || len(b.Pages()) != 2 || (tc.lost == sendTCF && a.stats.BitRate != 12000) {
			t.Errorf("loss %+v: %+v %v, %+v %v", tc, a.stats, a.Err(), b.stats, b.Err())
			continue
		}
		for i, page := range b.Pages() {
			if page.Fine != pages[i].Fine || !bytes.Equal(page.Pixels, pages[i].Pixels) {
				t.Errorf("loss %+v: incorrect page %d", tc, i)
			}
		}
	}
}

func TestSilentPeer(t *testing.T) {
	a, _ := NewSender([]Page{testPage(false)})
	var buf [160]int16
	for range 1800 {
		a.Transmit(buf[:])
	}
	if a.Err() != ErrTimeout || a.Stats().Pages != 0 {
		t.Fatal("missing DIS accepted")
	}
}

func TestECMPartialPages(t *testing.T) {
	// Dense raster exceeds a full 256 x 256 byte ECM block. Damage a
	// frame in the second block, then check the line split at the boundary.
	p := Page{Pixels: make([]byte, Stride*192), Fine: true}
	rand.New(rand.NewSource(42)).Read(p.Pixels)
	a, err := NewSender([]Page{p})
	if err != nil {
		t.Fatal(err)
	}
	b := NewReceiver()
	var x, y [160]int16
	damaged := false
	for range 10000 {
		a.Transmit(x[:])
		b.Transmit(y[:])
		if !damaged && a.state == sendPage && a.ecm.block == 1 && a.ecm.sent == 2 && a.ecm.pos > 600 {
			clear(x[:])
			damaged = true
		}
		b.Receive(x[:])
		a.Receive(y[:])
		if a.Err() != nil || b.Err() != nil || a.Done() && b.Done() {
			break
		}
	}
	if !damaged || !a.Done() || !b.Done() || a.Err() != nil || b.Err() != nil || a.Stats().RetransmittedFrames != 1 || len(b.Pages()) != 1 || !bytes.Equal(b.Pages()[0].Pixels, p.Pixels) {
		t.Fatalf("tx %+v %v, rx %+v %v", a.Stats(), a.Err(), b.Stats(), b.Err())
	}
}

func TestCall(t *testing.T) {
	for _, fine := range []bool{false, true} {
		pages := []Page{testPage(fine), {Pixels: make([]byte, Stride*27), Fine: fine}}
		a, err := NewSender(pages)
		if err != nil {
			t.Fatal(err)
		}
		b := NewReceiver()
		var x, y [127]int16
		for i := 0; i < 60*8000 && !(a.Done() && b.Done()); i += len(x) {
			a.Transmit(x[:])
			b.Transmit(y[:])
			for j := range x {
				x[j] = g711.DecodeA(g711.EncodeA(x[j]))
				y[j] = g711.DecodeMu(g711.EncodeMu(y[j]))
			}
			b.Receive(x[:])
			a.Receive(y[:])
			if a.Err() != nil || b.Err() != nil {
				t.Fatalf("at %.3fs: %d %v / %d %v, %d bits, %d rows", float64(i)/8000, a.state, a.Err(), b.state, b.Err(), b.nbits, b.image.page.Height())
			}
		}
		if !a.Done() || !b.Done() || a.Stats().Pages != 2 || b.Stats().Pages != 2 {
			t.Fatalf("incomplete: %d %+v %d %+v", a.state, a.Stats(), b.state, b.Stats())
		}
		for i, p := range b.Pages() {
			if !bytes.Equal(p.Pixels, pages[i].Pixels) || p.Fine != fine {
				t.Fatalf("page %d", i)
			}
		}
	}
}
