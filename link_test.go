package baudtone_test

import (
	"bytes"
	"context"
	"math/rand"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/simulation"
)

func TestReliablePCM(t *testing.T) {
	for _, mode := range []bt.LinkMode{bt.V42, bt.V42bis} {
		cfg := bt.Config{Standard: bt.V22bis, Link: bt.V42bis}
		a := newModem(t, cfg)
		cfg.Role, cfg.Link = bt.Answer, mode
		b := newModem(t, cfg)
		line, err := simulation.NewLine(simulation.Config{Codec: simulation.PCMA,
			Delay: 30 * time.Millisecond, SNR: 24, FrequencyShift: 2, ClockDriftPPM: 80,
			Interruptions: []simulation.Outage{{Start: 3 * time.Second, Duration: 15 * time.Millisecond}}})
		if err != nil {
			t.Fatal(err)
		}
		payload := bytes.Repeat([]byte("telephone\x00\xff"), 400)
		reply := make([]byte, 2000)
		rand.New(rand.NewSource(73)).Read(reply)
		res, err := simulation.Run(context.Background(), simulation.Call{Originator: a, Answerer: b, Line: line, Payload: payload, Reply: reply, Timeout: 45 * time.Second})
		x, y := a.Stats().Link, b.Stats().Link
		if err != nil || !bytes.Equal(res.ReceivedByOriginator, reply) || !bytes.Equal(res.ReceivedByAnswerer, payload) {
			t.Fatalf("exchange: %v, %+v %+v", err, x, y)
		}
		compressed := mode == bt.V42bis
		if x.TxCompression != compressed || y.RxCompression != compressed || (compressed && x.TxOctets >= uint64(len(payload)/2)) {
			t.Fatalf("negotiation: %+v %+v", x, y)
		}
		if x.Retransmissions+y.Retransmissions == 0 || x.BadFrames+y.BadFrames == 0 {
			t.Fatalf("outage did not exercise recovery: %+v %+v", x, y)
		}
		if err := a.Reset(); err != nil || a.Stats().Link.TxFrames != 0 || a.Carrier() {
			t.Fatal("reset retained LAPM state")
		}
	}
}

func TestLinkAllocations(t *testing.T) {
	cfg := bt.Config{Standard: bt.V22, Link: bt.V42bis}
	a := newModem(t, cfg)
	cfg.Role = bt.Answer
	b := newModem(t, cfg)
	var pcm [160]int16
	var buf [256]byte
	step := func() {
		a.Transmit(pcm[:])
		b.Receive(pcm[:])
		b.Transmit(pcm[:])
		a.Receive(pcm[:])
		b.ReadAvailable(buf[:])
	}
	for range 230 {
		step()
	}
	if !a.Carrier() || !b.Carrier() {
		t.Fatal("no LAPM carrier")
	}
	if n := testing.AllocsPerRun(300, func() { a.Write(buf[:3]); step() }); n != 0 {
		t.Errorf("%v allocations", n)
	}
	if b.Stats().RxBytes < 600 {
		t.Fatalf("stalled: %+v", b.Stats())
	}
}
