package dtmf_test

import (
	"math"
	"math/rand"
	"testing"
	"time"

	"baudtone/codec/g711"
	"baudtone/dtmf"
)

func TestKeypad(t *testing.T) {
	const keys = "123A456B789C*0#D00"
	for _, rate := range []int{8000, 11025, 44100, 48000, 192000} {
		tx, err := dtmf.NewGenerator(dtmf.Config{SampleRate: rate, Tone: 40 * time.Millisecond, Gap: 40 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		rx, err := dtmf.NewDetector(rate)
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.Queue("1?"); err != dtmf.ErrDigit {
			t.Fatal("invalid key accepted")
		}
		if err := tx.Queue(keys); err != nil {
			t.Fatal(err)
		}
		r := rand.New(rand.NewSource(47))
		var pcm [389]int16
		var got []byte
		total := 0
		for {
			n := tx.Generate(pcm[:1+r.Intn(len(pcm))])
			if n == 0 {
				break
			}
			total += n
			for i, x := range pcm[:n] {
				pcm[i] = g711.DecodeMu(g711.EncodeMu(x + int16(r.NormFloat64()*110)))
			}
			got = rx.Detect(got, pcm[:n])
		}
		if string(got) != keys || total != 2*(rate/25)*len(keys) {
			t.Errorf("%d Hz: %q, %d samples", rate, got, total)
		}
	}
}

func TestFrequencyAndDuration(t *testing.T) {
	for _, tt := range []struct {
		lo, hi, twist float64
		ms            int
		want          string
	}{
		{770, 1336, 0, 500, "5"},
		{770 * 1.015, 1336 * 0.985, -8, 100, "5"},
		{770 * 0.985, 1336 * 1.015, 4, 100, "5"},
		{770, 1336, 0, 23, ""},
		{770, 0, 0, 100, ""},
		{770, 1336, -12, 100, ""},
		{770, 1336, 7, 100, ""},
		{770 * 1.035, 1336, 0, 100, ""},
		{770, 1336 * 0.965, 0, 100, ""},
		{350, 440, 0, 500, ""},
	} {
		pcm := make([]int16, 8*(tt.ms+80))
		for i := range tt.ms * 8 {
			x := 2 * math.Pi * float64(i) / 8000
			pcm[320+i] = int16(5000 * (math.Sin(tt.lo*x) + math.Pow(10, tt.twist/20)*math.Sin(tt.hi*x)))
		}
		d, _ := dtmf.NewDetector(8000)
		if got := string(d.Detect(nil, pcm)); got != tt.want {
			t.Errorf("%+v: got %q", tt, got)
		}
	}
}

func TestSteadyState(t *testing.T) {
	tx, _ := dtmf.NewGenerator(dtmf.Config{})
	rx, _ := dtmf.NewDetector(8000)
	var pcm [1360]int16
	var dst [8]byte
	if n := testing.AllocsPerRun(30, func() {
		tx.Queue("8")
		tx.Generate(pcm[:])
		if n := len(rx.Detect(dst[:0], pcm[:])); n != 1 {
			t.Fatalf("%d events", n)
		}
	}); n != 0 {
		t.Errorf("%v allocations", n)
	}
}
