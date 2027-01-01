// Package stream adapts a PCM modem to net.Conn. Audio providers pace both
// directions independently and must allow concurrent ReadPCM, WritePCM and Close.
package stream

import (
	"context"
	"errors"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	bt "baudtone"
)

type addr string

func (a addr) Network() string { return "baudtone" }
func (a addr) String() string  { return string(a) }

type direction struct {
	busy chan struct{} // serialize operations, including cancellable Drain
	wake chan struct{} // progress for the current operation only
	// Protected by Conn.mu. Closing expired wakes every queued transfer.
	deadline time.Time
	expired  chan struct{}
	timer    *time.Timer
}

func newDirection() direction {
	return direction{busy: make(chan struct{}, 1), wake: make(chan struct{}, 1), expired: make(chan struct{})}
}

func (d *direction) notify() {
	select {
	case d.wake <- struct{}{}:
	default:
	}
}

// Conn is a full-duplex net.Conn backed by a modem and paced audio.
// Concurrent reads and writes are safe. SIP starts Run for you.
type Conn struct {
	m               bt.Modem
	audio           bt.Audio
	r, w            direction
	mu              sync.Mutex
	started, closed bool
	unread          []byte // received before remote hangup, protected by mu
	delivered       atomic.Uint64
	done, connected chan struct{}
	once            sync.Once
	err, closeErr   error
}

var _ net.Conn = (*Conn)(nil)

// New takes ownership of m and audio. Run must be called once.
func New(m bt.Modem, audio bt.Audio) *Conn {
	return &Conn{
		m: m, audio: audio, r: newDirection(), w: newDirection(),
		done: make(chan struct{}), connected: make(chan struct{}),
	}
}

// LocalAddr returns the local media address when supplied by the transport.
func (c *Conn) LocalAddr() net.Addr {
	if a, ok := c.audio.(interface{ LocalAddr() net.Addr }); ok {
		return a.LocalAddr()
	}
	return addr("local")
}

// RemoteAddr returns the peer media address when supplied by the transport.
func (c *Conn) RemoteAddr() net.Addr {
	if a, ok := c.audio.(interface{ RemoteAddr() net.Addr }); ok {
		return a.RemoteAddr()
	}
	return addr("remote")
}

// Stats returns the negotiated profile, rates and modem counters.
func (c *Conn) Stats() bt.Stats { return c.m.Stats() }

// Carrier reports whether the modem and any required data link are ready.
func (c *Conn) Carrier() bool { return c.m.Carrier() }

// State reports the current modem lifecycle state.
func (c *Conn) State() bt.State { return c.m.State() }

// SendBreak queues a serial BREAK on a framed connection without LAPM.
func (c *Conn) SendBreak(d time.Duration) error { return c.m.SendBreak(d) }

// Done closes on local shutdown, remote hangup or a terminal failure.
func (c *Conn) Done() <-chan struct{} { return c.done }

// LineRate reports the faster negotiated direction, or zero during training.
func (c *Conn) LineRate() int {
	s := c.Stats()
	return max(s.TxBitRate, s.RxBitRate)
}

// AudioCodec returns the negotiated RTP encoding name, or an empty string
// if the audio provider doesn't report a codec.
func (c *Conn) AudioCodec() string {
	if a, ok := c.audio.(interface{ AudioCodec() string }); ok {
		return a.AudioCodec()
	}
	return ""
}

// RTPStats describes the audio payload stream, excluding telephone events.
type RTPStats struct {
	Received, Sent, Reordered, Late, Duplicates, Dropped uint64
	MissingSamples                                       uint64
	Jitter                                               time.Duration
	ClockDriftPPM                                        float64
	CodecChanges, SwitchFailures                         uint64
}

// RTPStats returns zero counters for non-RTP transports.
func (c *Conn) RTPStats() RTPStats {
	if a, ok := c.audio.(interface{ RTPStats() RTPStats }); ok {
		return a.RTPStats()
	}
	return RTPStats{}
}

// Renegotiate requests a new RTP codec from a supporting transport.
func (c *Conn) Renegotiate(ctx context.Context, codec string) error {
	if a, ok := c.audio.(interface {
		Renegotiate(context.Context, string) error
	}); ok {
		return a.Renegotiate(ctx, codec)
	}
	return bt.ErrMode
}

// SendDTMF sends telephone events via a supporting audio transport. It
// never mixes tones into the modem signal. ErrMode means unavailable.
func (c *Conn) SendDTMF(ctx context.Context, keys string) error {
	if a, ok := c.audio.(interface {
		SendDTMF(context.Context, string) error
	}); ok {
		return a.SendDTMF(ctx, keys)
	}
	return bt.ErrMode
}

// ReadDTMF waits for one out-of-band keypad event.
func (c *Conn) ReadDTMF(ctx context.Context) (byte, error) {
	if a, ok := c.audio.(interface {
		ReadDTMF(context.Context) (byte, error)
	}); ok {
		return a.ReadDTMF(ctx)
	}
	return 0, bt.ErrMode
}

// saveUnread freezes the receive queue before the modem is released.
// The caller holds mu so reads cannot overtake the saved bytes.
func (c *Conn) saveUnread() {
	c.m.Hangup()
	var buf [4096]byte
	for {
		n, err := c.m.ReadAvailable(buf[:])
		c.unread = append(c.unread, buf[:n]...)
		if n == 0 || err != nil {
			return
		}
	}
}

func (c *Conn) stop(err error) {
	c.once.Do(func() {
		c.mu.Lock()
		if !c.closed && !c.m.Config().RawBits {
			c.saveUnread()
		}
		c.err = err
		close(c.done)
		for _, d := range []*direction{&c.r, &c.w} {
			if d.timer != nil {
				d.timer.Stop()
			}
			d.expired = nil // subsequent reads must see buffered data or the terminal error
		}
		c.mu.Unlock()

		c.closeErr = c.audio.Close()
		c.m.Close()
	})
}

// Close discards unread bytes and unblocks pending I/O.
func (c *Conn) Close() error {
	c.mu.Lock()
	c.closed = true
	c.unread = nil
	c.mu.Unlock()
	c.stop(net.ErrClosed)
	return c.closeErr
}

// Hangup is equivalent to Close.
func (c *Conn) Hangup() error { return c.Close() }

func (c *Conn) waitForWrite(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return c.err
	case <-c.w.wake:
		return nil
	}
}

// Drain waits for queued data to reach WritePCM and, with LAPM, for acknowledgment.
func (c *Conn) Drain(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return c.err
	case c.w.busy <- struct{}{}:
	}
	defer func() { <-c.w.busy }()
	// Both the gate and a cancellation can be ready at the same time.
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-c.done:
		return c.err
	default:
	}
	for !c.m.TxIdle() {
		if err := c.waitForWrite(ctx); err != nil {
			return err
		}
	}
	// Transmit keeps producing idle samples. Capture the target only once.
	goal := c.m.Stats().TxSamples
	for c.delivered.Load() < goal {
		if err := c.waitForWrite(ctx); err != nil {
			return err
		}
	}
	return nil
}

func (c *Conn) receive(ctx context.Context, block []int16) error {
	connected := false
	for ctx.Err() == nil {
		if err := c.audio.ReadPCM(ctx, block); err != nil {
			return err
		}
		if err := c.m.Receive(block); err != nil {
			return err
		}
		if !connected && c.m.Carrier() {
			close(c.connected)
			connected = true
		}
		c.r.notify()
	}
	return ctx.Err()
}

func (c *Conn) transmit(ctx context.Context, block []int16) error {
	for ctx.Err() == nil {
		if err := c.m.Transmit(block); err != nil {
			return err
		}
		if err := c.audio.WritePCM(ctx, block); err != nil {
			return err
		}
		c.delivered.Add(uint64(len(block)))
		c.w.notify()
	}
	return ctx.Err()
}

// Run pumps 20 ms blocks until failure, cancellation or Close.
func (c *Conn) Run(ctx context.Context) error {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return errors.New("stream: Run called twice")
	}
	c.started = true
	c.mu.Unlock()
	cfg := c.m.Config()
	if cfg.RawBits || cfg.SampleRate != c.audio.SampleRate() {
		c.stop(bt.ErrConfig)
		return c.err
	}
	if err := c.m.Start(); err != nil {
		c.stop(err)
		return c.err
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	result := make(chan error, 2)
	var wg sync.WaitGroup
	pump := func(run func(context.Context, []int16) error) {
		defer wg.Done()
		result <- run(ctx, make([]int16, cfg.SampleRate/50))
	}
	wg.Add(2)
	go pump(c.receive)
	go pump(c.transmit)
	select {
	case err := <-result:
		cancel()
		c.stop(err)
	case <-ctx.Done():
		c.stop(ctx.Err())
	case <-c.done:
		cancel()
	}
	wg.Wait()
	return c.err
}

// WaitCarrier waits for initial connection. Canceling ctx stops only the wait.
func (c *Conn) WaitCarrier(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-c.done:
		return c.err
	case <-c.connected:
		select {
		case <-c.done:
			return c.err
		default:
			return nil
		}
	}
}

// Answer checks for the answering role and calls WaitCarrier.
func (c *Conn) Answer(ctx context.Context) error {
	if c.m.Config().Role != bt.Answer {
		return bt.ErrConfig
	}
	return c.WaitCarrier(ctx)
}

// Originate checks for the calling role and calls WaitCarrier.
func (c *Conn) Originate(ctx context.Context) error {
	if c.m.Config().Role != bt.Originate {
		return bt.ErrConfig
	}
	return c.WaitCarrier(ctx)
}

// SetDeadline limits pending and future reads and writes. Zero clears both deadlines.
func (c *Conn) SetDeadline(t time.Time) error {
	if err := c.SetReadDeadline(t); err != nil {
		return err
	}
	return c.SetWriteDeadline(t)
}

// SetReadDeadline sets or clears the deadline for reads only.
func (c *Conn) SetReadDeadline(t time.Time) error { return c.set(&c.r, t) }

// SetWriteDeadline sets or clears the deadline for writes only.
func (c *Conn) SetWriteDeadline(t time.Time) error { return c.set(&c.w, t) }
func (c *Conn) set(d *direction, t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.done:
		return net.ErrClosed
	default:
	}
	if d.timer != nil {
		if !d.timer.Stop() {
			<-d.expired // wait for the previous callback to finish
		}
		d.timer = nil
	}
	// Keep the channel that pending transfers are already waiting on.
	select {
	case <-d.expired:
		d.expired = make(chan struct{})
	default:
	}
	d.deadline = t
	if !t.IsZero() {
		expired := d.expired
		if delay := time.Until(t); delay > 0 {
			d.timer = time.AfterFunc(delay, func() { close(expired) })
		} else {
			close(expired)
		}
	}
	return nil
}

// Read returns buffered bytes before the terminal error on remote hangup.
func (c *Conn) Read(p []byte) (int, error) { return c.transfer(&c.r, p) }

// Write queues bytes, waiting for space. Use Drain before closing to flush them.
func (c *Conn) Write(p []byte) (int, error) { return c.transfer(&c.w, p) }

// tryTransfer makes one nonblocking attempt, atomic with respect to stop.
func (c *Conn) tryTransfer(d *direction, p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return 0, net.ErrClosed
	}
	if c.err != nil {
		if d == &c.r && len(c.unread) != 0 {
			n := copy(p, c.unread)
			c.unread = c.unread[n:]
			if len(c.unread) == 0 {
				c.unread = nil
			}
			return n, nil
		}
		return 0, c.err
	}
	// The deadline can pass before the timer callback gets scheduled.
	if !d.deadline.IsZero() && !time.Now().Before(d.deadline) {
		return 0, os.ErrDeadlineExceeded
	}
	if d == &c.r {
		return c.m.ReadAvailable(p)
	}
	return c.m.Write(p)
}

func (c *Conn) transfer(d *direction, p []byte) (int, error) {
	c.mu.Lock()
	expired := d.expired
	c.mu.Unlock()
	select {
	case d.busy <- struct{}{}:
	case <-c.done:
		return c.tryTransfer(d, p) // may have buffered input after hangup
	case <-expired:
		return 0, os.ErrDeadlineExceeded
	}
	defer func() { <-d.busy }()
	n := 0
	for n < len(p) {
		size, err := c.tryTransfer(d, p[n:])
		n += size
		if d == &c.r {
			if size > 0 || err != nil {
				return n, err
			}
		} else if !errors.Is(err, bt.ErrFull) {
			return n, err
		}
		select {
		case <-c.done:
		case <-d.wake:
		case <-expired:
			return n, os.ErrDeadlineExceeded
		}
	}
	return n, nil
}
