//go:build scenarios

package sip

import (
	"math/rand"
	"slices"
	"testing"
	"time"
)

// Replay the same ten minutes of PCMA arrivals through the SIP receiver.
// No packets are lost in transit, so any gaps are due to playout timing.
func TestPlayoutScenarios(t *testing.T) {
	const frames = 30000
	const ms = time.Millisecond
	type packet struct {
		at time.Time
		ts uint32
	}
	start := time.Unix(1, 0)
	rng := rand.New(rand.NewSource(42))
	packets := make([]packet, frames)
	for i := range packets {
		jitter := time.Duration(rng.Int63n(int64(10 * ms)))
		switch {
		case i%1000 == 100:
			jitter += 80 * ms
		case i%200 == 100:
			jitter += 40 * ms
		}
		packets[i] = packet{start.Add(time.Duration(i)*20*ms + jitter), uint32(i * 160)}
	}
	slices.SortFunc(packets, func(a, b packet) int { return a.at.Compare(b.at) })
	for _, tc := range []struct {
		delay time.Duration
		late  uint64
	}{{0, 150}, {20 * ms, 150}, {60 * ms, 30}, {100 * ms, 0}} {
		t.Run(tc.delay.String(), func(t *testing.T) {
			q := playout{delay: tc.delay}
			format := &audioFormat{packetCodec: pcma}
			var payload [160]byte
			var dst [160]int16
			play := func(now time.Time) {
				if pcm, _, err := q.pop(now, dst[:]); err != nil || len(pcm) != 160 {
					t.Fatalf("playout at %v: %d samples, %v", now.Sub(start), len(pcm), err)
				}
			}
			for _, p := range packets {
				for q.delay > 0 && !q.due.IsZero() && q.due.Before(p.at) {
					play(q.due)
				}
				q.push(p.at, 1, p.ts, format, payload[:])
				if q.delay == 0 && q.count > 0 {
					play(p.at)
				}
			}
			for q.count > 0 {
				play(q.due)
			}
			t.Logf("buffer=%v late=%d/%d missing=%v", q.delay, q.stats.Late, frames,
				time.Duration(q.stats.MissingSamples)*samplePeriod)
			if q.next != frames*160 || q.stats.Late != tc.late || q.stats.MissingSamples != tc.late*160 || q.stats.Dropped != 0 {
				t.Errorf("want %d late packets, got %+v", tc.late, q.stats)
			}
		})
	}
}
