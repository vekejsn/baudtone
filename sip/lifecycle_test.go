//go:build soak

package sip_test

import (
	"context"
	"fmt"
	"runtime"
	"testing"
	"time"

	wire "github.com/emiago/sipgo/sip"

	bt "baudtone"
	"baudtone/sip"
)

// Run in a separate test process so other tests don't affect the counts.
func TestMediaLifecycle(t *testing.T) {
	type result struct {
		audio bt.Audio
		err   error
	}
	cycle := func(t *testing.T) {
		cfg := sip.Config{JitterBuffer: 20 * time.Millisecond}
		a, _ := endpointWith(t, cfg)
		b, port := endpointWith(t, cfg)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		ready := make(chan result, 1)
		go func() { c, err := b.AcceptAudio(ctx); ready <- result{c, err} }()
		tx, err := a.DialAudio(ctx, fmt.Sprintf("sip:test@127.0.0.1:%d", port))
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Close()
		r := <-ready
		if r.err != nil {
			t.Fatal(r.err)
		}
		defer r.audio.Close()
		var pcm [160]int16
		if err := tx.WritePCM(ctx, pcm[:]); err != nil {
			t.Fatal(err)
		}
		if err := r.audio.ReadPCM(ctx, pcm[:]); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("warmup", cycle)
	snapshot := func() (int, int64) {
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		return runtime.NumGoroutine(), int64(stats.HeapAlloc)
	}
	n, mem := snapshot()
	for i := range 24 {
		if !t.Run(fmt.Sprint(i), cycle) {
			return
		}
	}
	// A UDP dialog can remain reachable until the last transaction's
	// retransmission window expires, even after both listeners exit.
	_, pending := snapshot()
	time.Sleep(max(wire.Timer_L, wire.Timer_M, wire.Timer_J) + time.Second)
	now, live := snapshot()
	t.Logf("goroutines %d -> %d, heap delta %d bytes on close, %d after transaction expiry", n, now, pending-mem, live-mem)
	if now > n+1 || live-mem > 1<<20 {
		t.Fatal("SIP resources retained after transaction expiry")
	}
}
