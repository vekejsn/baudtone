package sip

import (
	"context"
	"math/bits"
	"sync"
	"time"

	"baudtone/stream"
)

const (
	samplePeriod = time.Second / 8000
	queueSize    = 32 // one bit per slot in playout.used
	queueMask    = queueSize - 1
)

type audioPacket struct {
	format  *audioFormat
	ts      uint32
	payload []byte // reuse each slot's high-water capacity
}

// Order by timestamp, not sequence: RFC 4733 shares the audio sequence
// counter. Decode ADPCM only at playout, in predictor history order.
type playout struct {
	mu                       sync.Mutex
	stats                    stream.RTPStats
	delay                    time.Duration
	ready                    chan struct{}
	waiting                  bool
	timer                    *time.Timer // single ReadPCM consumer
	err                      error
	slots                    [queueSize]audioPacket
	used                     uint32
	order                    [queueSize]uint8 // circular queue of slot indices, earliest first
	head, count              int
	ssrc, next, highest      uint32
	started                  bool
	underflow, packetSamples int
	due, last                time.Time
	clock                    sampleClock
	recent                   [queueSize]uint32
	seen                     uint64
}

// Estimate the relative rate from changes in mean transit time, rather
// than comparing two individual arrivals. A few milliseconds of jitter
// can easily exceed the drift accumulated over an entire window.
type sampleClock struct {
	elapsed, transit              time.Duration
	timeSum, transitSum           time.Duration
	previousTime, previousTransit time.Duration
	count                         int
}

func (c *sampleClock) observe(interval, transit time.Duration, ppm float64) float64 {
	const window = 8 * time.Second
	c.elapsed += interval
	c.transit += transit
	c.timeSum += c.elapsed
	c.transitSum += c.transit
	c.count++
	if c.elapsed < window {
		return ppm
	}
	meanTime := c.timeSum / time.Duration(c.count)
	meanTransit := c.transitSum / time.Duration(c.count)
	if c.previousTime < 0 {
		delta := meanTransit - c.previousTransit
		estimate := -1e6 * float64(delta) / float64(meanTime-c.previousTime)
		ppm = max(-500, min(500, ppm+(estimate-ppm)/3))
	}
	// Rebase at this packet so the sums stay bounded on long calls.
	*c = sampleClock{previousTime: meanTime - c.elapsed, previousTransit: meanTransit - c.transit}
	return ppm
}

func (q *playout) wake() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}

func (q *playout) push(now time.Time, ssrc, ts uint32, format *audioFormat, payload []byte) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.stats.Received++
	if len(payload) == 0 || len(payload) > 1500 {
		q.stats.Dropped++
		return
	}
	if q.last.IsZero() || q.ssrc != ssrc || q.underflow >= 8000 {
		for i := range q.slots {
			q.slots[i].format = nil
		}
		q.used, q.head, q.count, q.seen, q.underflow, q.started = 0, 0, 0, 0, 0, false
		q.packetSamples = 160 // until the first successfully decoded packet
		q.ssrc, q.next, q.highest = ssrc, ts, ts
		q.last, q.due = now, now.Add(q.delay)
		q.clock = sampleClock{}
		q.stats.ClockDriftPPM, q.stats.Jitter = 0, 0
	}
	delta := int32(ts - q.highest)
	if delta <= 0 {
		for _, recent := range q.recent[:min(q.seen, queueSize)] {
			if ts == recent {
				q.stats.Duplicates++
				return
			}
		}
	}
	earlier := int32(ts-q.next) < 0
	if earlier && (q.started || int32(q.next-ts) > int32(q.delay/samplePeriod)) {
		q.stats.Late++
		return
	}
	if q.count == len(q.slots) {
		q.stats.Dropped++
		return
	}
	if earlier {
		q.next = ts
	}
	q.recent[q.seen%queueSize] = ts
	q.seen++
	if delta < 0 {
		q.stats.Reordered++
	} else if delta > 0 {
		interval := now.Sub(q.last)
		transit := interval - time.Duration(delta)*samplePeriod
		q.stats.Jitter += (transit.Abs() - q.stats.Jitter) / 16
		q.last, q.highest = now, ts
		if transit.Abs() > time.Second {
			q.clock = sampleClock{}
		} else {
			q.stats.ClockDriftPPM = q.clock.observe(interval, transit, q.stats.ClockDriftPPM)
		}
	}
	// Reuse the lowest free payload buffer. Ordered arrivals append in
	// constant time; only reordered packets move indices, never payloads.
	i := bits.TrailingZeros32(^q.used)
	q.used |= 1 << i
	f := &q.slots[i]
	f.ts, f.format = ts, format
	f.payload = append(f.payload[:0], payload...)
	at := (q.head + q.count) & queueMask
	for at != q.head {
		prev := q.order[(at-1)&queueMask]
		if int32(ts-q.slots[prev].ts) >= 0 {
			break
		}
		q.order[at] = prev
		at = (at - 1) & queueMask
	}
	q.order[at] = uint8(i)
	q.count++
	// A scheduled reader already has a timer for the next sample. Packet
	// arrivals don't move that deadline, even when filling a gap.
	if q.waiting {
		q.waiting = false
		q.wake()
	}
}

func (q *playout) advance(n int) {
	// Slew playout instead of inserting or deleting waveform samples.
	q.started = true
	q.next += uint32(n)
	q.due = q.due.Add(time.Duration(float64(time.Duration(n)*samplePeriod) / (1 + q.stats.ClockDriftPPM/1e6)))
}

func (q *playout) silence(dst []int16, n int) ([]int16, time.Duration, error) {
	q.stats.MissingSamples += uint64(n)
	q.advance(n)
	if cap(dst) < n {
		dst = make([]int16, n)
	} else {
		dst = dst[:n]
		clear(dst)
	}
	return dst, 0, nil
}

// pop returns decoded audio, or the remaining wait until the next packet.
// A negative wait means that there is no packet to schedule yet.
func (q *playout) pop(now time.Time, dst []int16) ([]int16, time.Duration, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for q.count > 0 {
		if wait := q.due.Sub(now); q.delay > 0 && wait > 0 {
			return nil, wait, nil
		}
		i := q.order[q.head]
		first := &q.slots[i]
		gap := int32(first.ts - q.next)
		if gap > 0 {
			if q.delay > 0 && gap <= 8000 {
				return q.silence(dst, min(q.packetSamples, int(gap)))
			}
			q.stats.MissingSamples += uint64(gap)
			q.next, q.due = first.ts, now
		}
		payload, format := first.payload, first.format
		first.payload, first.format = payload[:0], nil
		q.used &^= 1 << i
		q.head = (q.head + 1) & queueMask
		q.count--
		if gap < 0 {
			q.stats.Late++
			continue
		}
		samples, err := format.decode(dst[:0], payload)
		if err != nil || len(samples) == 0 {
			q.stats.Dropped++
			continue
		}
		q.underflow = 0
		q.packetSamples = len(samples)
		q.advance(len(samples))
		return samples, 0, nil
	}
	// Keep the sample clock running through short outages, even when no
	// later packet has arrived yet. After one second, wait for a new anchor.
	if q.err == nil && q.started && q.delay > 0 && q.underflow < 8000 {
		if wait := q.due.Sub(now); wait > 0 {
			return nil, wait, nil
		}
		// The peer's packet duration can differ from our 20 ms writes.
		n := min(q.packetSamples, 8000-q.underflow)
		q.underflow += n
		return q.silence(dst, n)
	}
	q.waiting = q.err == nil
	return nil, -1, q.err
}

func (q *playout) read(ctx context.Context, dst []int16) ([]int16, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		pcm, wait, err := q.pop(time.Now(), dst)
		if err != nil || len(pcm) > 0 {
			return pcm, err
		}
		var tick <-chan time.Time
		if wait >= 0 {
			if q.timer == nil {
				q.timer = time.NewTimer(wait)
			} else {
				q.timer.Reset(wait)
			}
			tick = q.timer.C
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-q.ready:
		case <-tick:
		}
	}
}
