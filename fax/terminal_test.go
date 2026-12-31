package fax

import (
	"bytes"
	"context"
	"net"
	"testing"

	"baudtone/t38"
)

type blockedRelay struct{ net.Conn }

func (blockedRelay) Parameters() t38.Parameters { return t38.Parameters{} }

func TestCancelRelay(t *testing.T) {
	a, b := net.Pipe()
	defer b.Close()
	s, _ := NewSender([]Page{testPage(true)})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- s.RunT38(ctx, blockedRelay{a}) }()
	// Consume one byte so the first datagram write remains blocked.
	var one [1]byte
	if _, err := b.Read(one[:]); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := <-result; err != context.Canceled {
		t.Fatal(err)
	}
}

func TestRelayLoss(t *testing.T) {
	for _, loss := range []int{2, 3} {
		src := []Page{testPage(false), testPage(true)}
		a, _ := NewSender(src)
		b := NewReceiver()
		caller, _ := a.T38(0)
		answer, _ := b.T38(0)
		var tx t38.Encoder
		var rx t38.Decoder
		dropped := 0
		for range 4000 {
			if msg := caller.Tick(); len(msg) > 0 {
				packet, err := tx.Encode(msg)
				if err != nil {
					t.Fatal(err)
				}
				if a.state == sendPage && a.ecm.sent == 2 && dropped < loss {
					dropped++
				} else {
					if err = rx.Decode(packet, func(p []byte, gap int) {
						if err := answer.ReceiveIFP(p, gap); err != nil {
							t.Fatal(err)
						}
					}); err != nil {
						t.Fatal(err)
					}
				}
			}
			if msg := answer.Tick(); len(msg) > 0 {
				if err := caller.ReceiveIFP(msg, 0); err != nil {
					t.Fatal(err)
				}
			}
			if a.Done() && b.Done() {
				break
			}
		}
		if !a.Done() || !b.Done() || a.Err() != nil || b.Err() != nil || len(b.Pages()) != 2 || rx.Recovered != 2 || int(rx.Lost) != loss-2 || a.stats.RetransmittedFrames != loss-2 {
			t.Fatalf("loss %d: tx %+v %v rx %+v %v UDPTL %+v", loss, a.stats, a.Err(), b.stats, b.Err(), rx)
		}
		for i, p := range b.Pages() {
			if p.Fine != src[i].Fine || !bytes.Equal(p.Pixels, src[i].Pixels) {
				t.Fatalf("loss %d page %d", loss, i)
			}
		}
	}
}
