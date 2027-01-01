package v32

import "testing"

func TestTransmitLead(t *testing.T) {
	// Compare a large transmit lead with a sample-at-a-time reference.
	// Start the backlog after the initial ring has wrapped.
	a := NewBis(false, 14400, 8000, 100, 0, 26400)
	b := NewBis(false, 14400, 8000, 100, 0, 26400)
	for round := range 2 {
		for _, n := range []int{160, 160, 160, 160, 160, 160, 160, 2000, 4096} {
			for range n {
				a.Next(nil)
			}
			for i := range n {
				b.Next(nil)
				a.Push(0, nil)
				b.Push(0, nil)
				if i%128 == 0 && a.echo != b.echo {
					t.Fatalf("round %d: echo history differs at sample %d of %d", round, i, n)
				}
			}
		}
		a.Reset()
		b.Reset()
	}
}
