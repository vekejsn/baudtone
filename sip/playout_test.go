package sip

import (
	"bytes"
	"cmp"
	"context"
	"math"
	"math/rand"
	"slices"
	"testing"
	"time"

	"baudtone/codec/g711"
)

func TestPlayoutOrderAndLoss(t *testing.T) {
	q := playout{delay: 60 * time.Millisecond}
	codec, _ := newPacketCodec("PCMA")
	f := &audioFormat{packetCodec: codec}
	start := time.Unix(1, 0)
	push := func(i int) {
		var payload [160]byte
		payload[0] = g711.EncodeA(int16(1000 + i*1000))
		q.push(start, 1, uint32(i*160-320), f, payload[:])
	}
	// Cross the RTP timestamp wrap, with the first two packets swapped.
	for _, i := range []int{1, 0, 2, 2, 4} {
		push(i)
	}
	dst := make([]int16, 160)
	if pcm, wait, _ := q.pop(start, dst); len(pcm) != 0 || wait != q.delay {
		t.Fatal("no initial hold")
	}
	for i := range 5 {
		pcm, _, err := q.pop(start.Add(q.delay+time.Duration(i)*20*time.Millisecond), dst)
		want := g711.DecodeA(g711.EncodeA(int16(1000 + i*1000)))
		if i == 3 {
			want = 0
		}
		if err != nil || len(pcm) != 160 || pcm[0] != want {
			t.Fatalf("frame %d: %v %v", i, pcm, err)
		}
	}
	push(3)
	if s := q.stats; s.MissingSamples != 160 || s.Late != 1 || s.Duplicates != 1 || s.Reordered != 1 {
		t.Fatal(s)
	}
	if pcm, _, _ := q.pop(start.Add(q.delay+100*time.Millisecond), dst); len(pcm) != 160 || pcm[0] != 0 || q.stats.MissingSamples != 320 {
		t.Fatal("empty buffer did not preserve the audio clock")
	}
}

func TestPlayoutFullRing(t *testing.T) {
	q := playout{delay: 40 * time.Millisecond, ready: make(chan struct{}, 1)}
	f := &audioFormat{packetCodec: pcma}
	start := time.Unix(1, 0)
	push := func(i int) {
		q.push(start, 1, uint32(i*8), f, bytes.Repeat([]byte{byte(i)}, 8))
	}
	var dst [8]int16
	if _, wait, _ := q.pop(start, dst[:]); wait >= 0 {
		t.Fatal("expected to wait for the first packet")
	}
	push(0)
	select {
	case <-q.ready:
	default:
		t.Fatal("first packet did not wake the reader")
	}
	if _, wait, _ := q.pop(start, dst[:]); wait != q.delay {
		t.Fatal("lost initial playout deadline")
	}
	// Fill the ring backwards, release some slots, then insert across
	// the wrap. A dropped arrival must be accepted when retried.
	for i := 31; i > 0; i-- {
		push(i)
	}
	push(32)
	for i := range 48 {
		if i == 16 {
			for j := 47; j >= 32; j-- {
				push(j)
			}
		}
		pcm, _, err := q.pop(q.due, dst[:])
		if err != nil || len(pcm) != 8 || pcm[0] != g711.DecodeA(byte(i)) {
			t.Fatalf("packet %d: %v %v", i, pcm, err)
		}
	}
	if q.stats.Dropped != 1 || q.stats.MissingSamples != 0 || q.count != 0 || len(q.ready) != 0 {
		t.Fatalf("queued %d, wakeups %d, stats %+v", q.count, len(q.ready), q.stats)
	}
}

func TestPlayoutEmptyQueueLoss(t *testing.T) {
	codec, _ := newPacketCodec("PCMA")
	f := &audioFormat{packetCodec: codec}
	for _, n := range []int{80, 240} {
		q := playout{delay: 5 * time.Millisecond}
		now := time.Unix(1, 0)
		dst := make([]int16, n)
		for i := range 5 {
			if i != 2 {
				q.push(now, 1, uint32(i*n), f, make([]byte, n))
			}
			pcm, _, err := q.pop(now.Add(q.delay), dst)
			if err != nil || len(pcm) != n || (pcm[0] == 0) != (i == 2) {
				t.Fatalf("%d samples/packet, packet %d: got %d samples, %v", n, i, len(pcm), err)
			}
			now = now.Add(time.Duration(n) * samplePeriod)
		}
		if q.stats.Late != 0 || q.stats.MissingSamples != uint64(n) {
			t.Fatalf("%d samples/packet: %+v", n, q.stats)
		}
	}
}

func TestPlayoutClockRecovery(t *testing.T) {
	for _, ppm := range []float64{-200, 200} {
		q := playout{delay: 40 * time.Millisecond}
		codec, _ := newPacketCodec("PCMU")
		f := &audioFormat{packetCodec: codec}
		start := time.Unix(1, 0)
		var buf [160]byte
		var dst [160]int16
		var arrival time.Time
		for i := range 12000 {
			arrival = start.Add(time.Duration(float64(i) * 2e7 / (1 + ppm/1e6)))
			q.push(arrival, 1, uint32(i*160), f, buf[:])
			if pcm, _, err := q.pop(arrival.Add(60*time.Millisecond), dst[:]); err != nil || len(pcm) != 160 {
				t.Fatalf("playout failed at packet %d", i)
			}
		}
		if math.Abs(q.stats.ClockDriftPPM-ppm) > 2 || q.due.Sub(arrival.Add(60*time.Millisecond)).Abs() > 8*time.Millisecond {
			t.Fatalf("drift %v: estimated %v, skew %v", ppm, q.stats.ClockDriftPPM, q.due.Sub(arrival))
		}
	}
}

// Exercise the clock with independent arrival and playout schedules. A
// 200 ppm offset accumulates 120 ms in ten minutes, twice the buffer depth.
func TestPlayoutDriftWithJitter(t *testing.T) {
	for _, period := range []time.Duration{19996 * time.Microsecond, 20004 * time.Microsecond} {
		for _, loss := range []bool{false, true} {
			checkPlayout(t, period, loss)
		}
	}
}

func checkPlayout(t *testing.T, period time.Duration, loss bool) {
	t.Helper()
	rng := rand.New(rand.NewSource(42))
	type packet struct {
		at time.Duration
		ts uint32
	}
	const frames = 30000
	packets := make([]packet, 0, frames)
	for i := range frames {
		if loss && i > 0 && i < frames-1 && rng.Intn(100) == 0 {
			continue
		}
		packets = append(packets, packet{time.Duration(i)*period + time.Duration(rng.Int63n(int64(30*time.Millisecond))), uint32(i * 160)})
	}
	slices.SortFunc(packets, func(a, b packet) int { return cmp.Compare(a.at, b.at) })
	q := playout{delay: 60 * time.Millisecond}
	codec, _ := newPacketCodec("PCMU")
	f := &audioFormat{packetCodec: codec}
	start := time.Unix(1, 0)
	var buf [160]byte
	var dst [160]int16
	for _, p := range packets {
		now := start.Add(p.at)
		for !q.due.IsZero() && q.due.Before(now) {
			if pcm, _, _ := q.pop(q.due, dst[:]); len(pcm) != 160 {
				t.Fatal("playout stalled")
			}
		}
		q.push(now, 1, p.ts, f, buf[:])
	}
	for q.count > 0 {
		if pcm, _, err := q.pop(q.due, dst[:]); err != nil || len(pcm) != 160 {
			t.Fatal("failed to drain playout")
		}
	}
	missing := uint64(frames-len(packets)) * 160
	if q.next != frames*160 || q.stats.MissingSamples != missing || q.stats.Late != 0 || q.stats.Dropped != 0 || q.stats.Reordered == 0 || q.stats.Jitter == 0 ||
		q.due.Sub(start.Add(time.Duration(q.next/160)*period+q.delay)).Abs() > 35*time.Millisecond {
		t.Errorf("period %v, expected %d missing samples, stats %+v, queued %d", period, missing, q.stats, q.count)
	}
}

func BenchmarkRTPPlayout(b *testing.B) {
	q := playout{}
	codec, _ := newPacketCodec("PCMU")
	f := &audioFormat{packetCodec: codec}
	var buf [160]byte
	var dst [160]int16
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := audio{queue: &q, decoded: make([]int16, 0, 320)}
	now := time.Now()
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		q.push(now, 1, uint32(i*160), f, buf[:])
		if err := a.ReadPCM(ctx, dst[:]); err != nil {
			b.Fatal(err)
		}
		now = now.Add(20 * time.Millisecond)
	}
}
