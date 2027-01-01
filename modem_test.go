package baudtone_test

import (
	"bytes"
	"errors"
	"math/rand"
	"testing"
	"time"

	bt "baudtone"
)

func newModem(t *testing.T, c bt.Config) bt.Modem {
	t.Helper()
	m, err := bt.New(c)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	return m
}

func passPCM(t *testing.T, from, to bt.Modem, pcm []int16) {
	t.Helper()
	if err := from.Transmit(pcm); err != nil {
		t.Fatal(err)
	}
	if err := to.Receive(pcm); err != nil {
		t.Fatal(err)
	}
}

func TestDuplex(t *testing.T) {
	for _, s := range []bt.Standard{bt.V21, bt.Bell103, bt.V23, bt.V22, bt.Bell212A, bt.V22bis} {
		for _, rate := range []int{8000, 44100} {
			t.Run(s.String(), func(t *testing.T) {
				t.Parallel()
				c := bt.Config{Standard: s, SampleRate: rate, ReverseChannels: s == bt.V23 && rate != 8000}
				if s == bt.V22 || s == bt.V22bis {
					c.Training.GuardToneHz = 1800
					if rate == 44100 {
						c.Training.GuardToneHz = 550
					}
				}
				a := newModem(t, c)
				c.Role = bt.Answer
				b := newModem(t, c)
				tx, rx, _ := c.Channels()
				forward := make([]byte, rx.BitRate)
				reverse := make([]byte, tx.BitRate)
				r := rand.New(rand.NewSource(42))
				r.Read(forward)
				r.Read(reverse)
				a.Write(forward)
				b.Write(reverse)
				p := make([]int16, 777)
				for n := 0; n < 15*rate; {
					v := p[:1+r.Intn(len(p))]
					passPCM(t, a, b, v)
					passPCM(t, b, a, v)
					n += len(v)
				}
				check(t, a, reverse)
				check(t, b, forward)
				if a.Stats().RxBitRate != tx.BitRate || b.Stats().RxBitRate != rx.BitRate {
					t.Fatalf("unexpected rates %d and %d", a.Stats().RxBitRate, b.Stats().RxBitRate)
				}
			})
		}
	}
}

func check(t *testing.T, m bt.Modem, want []byte) {
	t.Helper()
	p := make([]byte, len(want)+8)
	n, err := m.ReadAvailable(p)
	if err != nil || !bytes.Equal(p[:n], want) {
		at := 0
		for at < min(n, len(want)) && p[at] == want[at] {
			at++
		}
		t.Fatalf("got %d want %d first mismatch %d, err=%v stats=%+v", n, len(want), at, err, m.Stats())
	}
}

func TestCarrier(t *testing.T) {
	a := newModem(t, bt.Config{Standard: bt.V23, Role: bt.Answer, Training: bt.TrainingConfig{AnswerTone: 200 * time.Millisecond}})
	b := newModem(t, bt.Config{Standard: bt.V23})
	p := make([]int16, 1600)
	a.Transmit(p)
	b.Receive(p)
	if b.Carrier() {
		t.Fatal("acquired on answer tone")
	}
	events := make([]bt.Event, 16)
	seen := false
	for _, e := range events[:b.ReadEvents(events)] {
		seen = seen || e.Type == bt.AnswerToneDetected
	}
	if !seen {
		t.Fatal("missed answer tone")
	}
	a.Transmit(p)
	b.Receive(p)
	if !b.Carrier() {
		t.Fatal("no carrier")
	}
	a.SendBreak(time.Millisecond * 50)
	a.Transmit(p)
	b.Receive(p)
	if b.Stats().Breaks != 1 {
		t.Fatal(b.Stats())
	}
	clear(p)
	if !errors.Is(b.Receive(p), bt.ErrDisconnected) || b.Carrier() {
		t.Fatal("carrier retained")
	}
	b.Reset()
	if b.State() != bt.Idle || b.Stats().RxSamples != 0 {
		t.Fatal("reset")
	}
}

func TestPartialRawWrite(t *testing.T) {
	m := newModem(t, bt.Config{Standard: bt.V21, RawBits: true, BufferSize: 5})
	for _, tc := range []struct {
		bits []byte
		n    int
		err  error
	}{
		{[]byte{1, 0, 2, 1}, 2, bt.ErrConfig},
		{[]byte{0, 1}, 2, nil},
		{[]byte{1, 2}, 1, bt.ErrConfig},
		{[]byte{0, 2}, 0, bt.ErrFull},
	} {
		if n, err := m.WriteBits(tc.bits); n != tc.n || err != tc.err {
			t.Fatalf("WriteBits(%v): got %d, %v; want %d, %v", tc.bits, n, err, tc.n, tc.err)
		}
	}
}

func TestSteadyState(t *testing.T) {
	for _, standard := range []bt.Standard{bt.Bell103, bt.V22, bt.Bell212A, bt.V22bis} {
		a := newModem(t, bt.Config{Standard: standard})
		b := newModem(t, bt.Config{Standard: standard, Role: bt.Answer})
		p := make([]int16, 160)
		for range 220 {
			passPCM(t, a, b, p)
			passPCM(t, b, a, p)
		}
		if !a.Carrier() || !b.Carrier() {
			t.Fatalf("%v: failed to connect", standard)
		}
		d := []byte("X")
		if n := testing.AllocsPerRun(200, func() {
			a.Write(d)
			a.Transmit(p)
			b.Receive(p)
			b.ReadAvailable(d)
			b.Transmit(p)
			a.Receive(p)
		}); n != 0 {
			t.Fatalf("%v allocations", n)
		}
	}
}

func TestPhaseCarrier(t *testing.T) {
	for _, standard := range []bt.Standard{bt.V22, bt.Bell212A, bt.V22bis} {
		a := newModem(t, bt.Config{Standard: standard})
		b := newModem(t, bt.Config{Standard: standard, Role: bt.Answer, Training: bt.TrainingConfig{AnswerTone: 500 * time.Millisecond}})
		// If we only listen to the answer signal it must never be treated
		// as user data, even after the caller would normally respond.
		p := make([]int16, 160)
		for range 200 {
			b.Transmit(p)
			a.Receive(p)
			a.Transmit(p)
			clear(p) // suppress the caller's response without stopping either clock
			b.Receive(p)
		}
		if a.Carrier() || a.Stats().RxBits != 0 {
			t.Fatalf("%v acquired on answer signal", standard)
		}
		for range 120 {
			passPCM(t, a, b, p)
			passPCM(t, b, a, p)
		}
		if !a.Carrier() || !b.Carrier() {
			t.Fatalf("%v: training failed", standard)
		}
		if err := a.Receive(make([]int16, 2400)); err != bt.ErrDisconnected || a.Carrier() {
			t.Fatalf("%v: lost carrier %v", standard, err)
		}
		if n, _ := a.ReadAvailable(make([]byte, 16)); n != 0 {
			t.Fatalf("%v: %d spurious bytes on silence", standard, n)
		}
	}
}

func TestBellAnswerSequence(t *testing.T) {
	// Bell 212A high speed (CML CMX869A application note, Fig. 1).
	const rate = 8000
	a := newModem(t, bt.Config{Standard: bt.Bell212A})
	b := newModem(t, bt.Config{Standard: bt.Bell212A, Role: bt.Answer})
	delay := make([]int16, 2*rate)
	b.Transmit(delay)
	for _, v := range delay {
		if v != 0 {
			t.Fatal("answerer transmitted during billing delay")
		}
	}
	tone := make([]int16, rate)
	b.Transmit(tone)
	cycles := 0
	for i, x := range tone {
		if i > 0 && tone[i-1] <= 0 && x > 0 {
			cycles++
		}
	}
	if cycles != 2225 {
		t.Fatalf("answer tone: got %d Hz", cycles)
	}
	var sample [1]int16
	for i, x := range tone {
		sample[0] = x
		a.Receive(sample[:])
		a.Transmit(sample[:])
		if sample[0] != 0 {
			delay := time.Second * time.Duration(i) / rate
			if delay < 551*time.Millisecond || delay > 671*time.Millisecond {
				t.Fatalf("response after %s", delay)
			}
			return
		}
	}
	t.Fatal("no caller response")
}

func TestFraming(t *testing.T) {
	for _, cfg := range []bt.SerialConfig{bt.Serial7E1(), bt.Serial7O1(), bt.Serial8N1(), bt.Serial8E1(), bt.Serial8N2()} {
		a := newModem(t, bt.Config{Standard: bt.V21, Serial: cfg})
		b := newModem(t, bt.Config{Standard: bt.V21, Role: bt.Answer, Serial: cfg})
		p := make([]int16, 5000)
		a.Write([]byte{0, 85, 127, 255})
		passPCM(t, a, b, p)
		check(t, b, []byte{0, 85, 127, byte(1<<cfg.DataBits - 1)})
	}
}

func TestTimeoutAndOverflow(t *testing.T) {
	silent := newModem(t, bt.Config{Standard: bt.V21, Training: bt.TrainingConfig{Timeout: time.Second}})
	if err := silent.Receive(make([]int16, 8000)); err != bt.ErrTimeout {
		t.Fatal(err)
	}
	a := newModem(t, bt.Config{Standard: bt.V21, Serial: bt.Serial7E1()})
	b := newModem(t, bt.Config{Standard: bt.V21, Role: bt.Answer, Serial: bt.Serial7O1()})
	a.Write([]byte{1, 2, 3})
	p := make([]int16, 4000)
	a.Transmit(p)
	b.Receive(p)
	if b.Stats().ParityErrors != 3 {
		t.Fatal(b.Stats())
	}
	c := newModem(t, bt.Config{Standard: bt.V21, Role: bt.Answer, Serial: bt.Serial7E1(), BufferSize: 1})
	c.Receive(p)
	if c.Stats().Overflows != 2 {
		t.Fatal(c.Stats())
	}
	check(t, c, []byte{1})
}
