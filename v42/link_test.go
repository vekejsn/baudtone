package v42_test

import (
	"bytes"
	"math/rand"
	"testing"

	"baudtone/v42"
)

func TestRecovery(t *testing.T) {
	for _, scenario := range []string{"corrupt", "lost last frame", "lost ack", "busy reader", "wrap"} {
		t.Run(scenario, func(t *testing.T) {
			size := 1024
			if scenario == "wrap" {
				size = 128 * 270
			}
			src := make([]byte, size)
			rand.New(rand.NewSource(42)).Read(src)
			a, b := v42.New(true, false), v42.New(false, false)
			a.Start(2400)
			b.Start(2400)
			left := src
			get := func(dst []byte) int {
				n := copy(dst, left)
				left = left[n:]
				return n
			}
			var received []byte
			var buf [128]byte
			target := uint64(2)
			switch scenario {
			case "wrap":
				target = 128
			case "lost last frame", "lost ack":
				target = 8
			}
			age := -1
			for tick := 0; tick < 450000; tick++ {
				x, y := a.NextBit(get), b.NextBit(nil)
				if age >= 0 || scenario == "lost ack" && b.Stats().RxFrames == target ||
					scenario != "lost ack" && a.Stats().TxFrames == target {
					age++
				}
				switch scenario {
				case "corrupt", "wrap":
					if age == 87 {
						x ^= 1
					}
				case "lost last frame":
					if age >= 0 && age < 1300 {
						x = 1
					}
				case "lost ack":
					if age >= 0 && age < 256 {
						y = 1
					}
				}
				b.ReceiveBit(x)
				a.ReceiveBit(y)
				if scenario != "busy reader" || tick > 15000 {
					n := b.Read(buf[:])
					received = append(received, buf[:n]...)
				}
				if a.Err() != nil || b.Err() != nil {
					t.Fatalf("tick %d: %v, %v", tick, a.Err(), b.Err())
				}
				if len(left) == 0 && a.Idle() {
					break
				}
			}
			if !bytes.Equal(received, src) || !a.Idle() {
				t.Fatalf("received %d/%d: %+v %+v", len(received), len(src), a.Stats(), b.Stats())
			}
			if scenario != "lost ack" && a.Stats().Retransmissions == 0 {
				t.Fatal("did not retransmit")
			}
			if scenario == "corrupt" && b.Stats().BadFrames == 0 {
				t.Fatal("missed damaged frame")
			}
		})
	}
}

func TestNoResponse(t *testing.T) {
	for _, caller := range []bool{false, true} {
		l := v42.New(caller, true)
		l.Start(1200)
		for range 1200 {
			l.NextBit(nil)
			l.ReceiveBit(1)
		}
		if l.Err() != v42.ErrTimeout || l.Connected() {
			t.Fatal("silent peer accepted")
		}
	}
}
