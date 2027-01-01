// Package hayes presents a telephone line to a serial terminal using AT
// commands. A single event loop owns the command parser and call state.
package hayes

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

var (
	ErrBusy       = errors.New("hayes: busy")
	ErrNoDialTone = errors.New("hayes: no dial tone")
)

// Call is an established binary data stream. Close must interrupt I/O.
// Streams that retrain can implement LineRate() int to override Rate on CONNECT.
type Call struct {
	io.ReadWriteCloser
	Rate int
}

// Offer is an unanswered call. Done signals that the caller has gone away.
type Offer interface {
	Done() <-chan struct{}
	Answer(context.Context) (*Call, error)
	Reject() error
}

// Line methods may run concurrently. Dial and Answer use their context for
// setup only. WaitRing must return promptly when the context is cancelled.
type Line interface {
	Dial(ctx context.Context, destination string) (*Call, error)
	WaitRing(context.Context) (Offer, error)
}

type Config struct {
	Line         Line
	AutoAnswer   int           // S0: number of rings, zero for manual answer
	RingInterval time.Duration // defaults to six seconds
}

type offerEvent struct {
	offer Offer
	err   error
}
type result struct {
	call *Call
	err  error
}
type packet struct {
	data []byte
	err  error
}

type modem struct {
	ctx      context.Context
	terminal io.ReadWriteCloser
	cfg      Config
	workers  sync.WaitGroup
	profile
	command          []byte
	previous         string
	overflow, skipLF bool
	outputErr        error

	offer          Offer
	ring           *time.Timer
	setup          chan result
	setupDeadline  *time.Timer
	cancelSetup    context.CancelFunc
	call           *Call
	cancelCall     context.CancelFunc
	rx             chan packet
	tx             chan []byte
	writeErr       chan error
	outbound, held []byte
	online         bool
	last           time.Time
	pluses         int
	escape         *time.Timer
}

// Run takes ownership of terminal, but not the Line. Terminal must support
// concurrent Read, Write and Close. A nil Line permits offline AT commands.
func Run(ctx context.Context, terminal io.ReadWriteCloser, cfg Config) error {
	if cfg.AutoAnswer < 0 || cfg.AutoAnswer > 255 || cfg.RingInterval < 0 {
		return errors.New("hayes: invalid ring settings")
	}
	if cfg.RingInterval == 0 {
		cfg.RingInterval = 6 * time.Second
	}
	ctx, cancel := context.WithCancel(ctx)
	m := &modem{ctx: ctx, terminal: terminal, cfg: cfg}
	m.defaults()
	stop := context.AfterFunc(ctx, func() { terminal.Close() })
	defer func() {
		if stop() {
			terminal.Close()
		}
		cancel()
		m.hangup()
		m.workers.Wait()
	}()
	input := make(chan packet)
	m.start(func() { read(ctx, terminal, input) })
	var offers chan offerEvent
	if cfg.Line != nil {
		offers = make(chan offerEvent)
		m.start(func() {
			for {
				o, err := cfg.Line.WaitRing(ctx)
				select {
				case offers <- offerEvent{o, err}:
				case <-ctx.Done():
					if o != nil {
						o.Reject()
					}
					return
				}
				if err != nil {
					return
				}
			}
		})
	}
	for m.outputErr == nil {
		var withdrawn <-chan struct{}
		if m.offer != nil {
			withdrawn = m.offer.Done()
		}
		var send chan []byte
		if len(m.outbound) > 0 {
			send = m.tx
		}
		in := input
		// Apply backpressure to a fast DTE without blocking the other direction.
		if len(m.outbound) >= 8192 {
			in = nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case p := <-in:
			if p.err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if p.err == io.EOF {
					return nil
				}
				return p.err
			}
			m.input(p.data)
		case o := <-offers:
			if o.err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return o.err
			}
			if m.offer != nil || m.call != nil || m.setup != nil {
				m.start(func() { o.offer.Reject() })
			} else {
				m.offer = o.offer
				m.indicateRing()
			}
		case <-withdrawn:
			m.clearOffer()
			m.report(noCarrier)
		case <-timer(m.ring):
			m.indicateRing()
		case <-timer(m.setupDeadline):
			m.endSetup()
			m.report(noAnswer)
		case r := <-m.setup:
			m.endSetup()
			if r.err != nil {
				switch {
				case errors.Is(r.err, ErrBusy):
					m.report(busy)
				case errors.Is(r.err, ErrNoDialTone):
					m.report(noDialTone)
				case errors.Is(r.err, context.DeadlineExceeded):
					m.report(noAnswer)
				default:
					m.report(noCarrier)
				}
			} else {
				m.connected(r.call)
			}
		case send <- m.outbound:
			m.outbound = nil
		case <-m.writeErr:
			m.hangup()
			m.report(noCarrier)
		case p := <-m.rx:
			switch {
			case p.err != nil:
				m.hangup()
				m.report(noCarrier)
			case m.online:
				m.write(p.data)
			case len(m.held)+len(p.data) <= 8192:
				m.held = append(m.held, p.data...)
			default: // Do not silently drop bytes while escaped.
				m.hangup()
				m.report(noCarrier)
			}
		case <-timer(m.escape):
			m.endGuard()
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return m.outputErr
}

func (m *modem) start(fn func()) {
	m.workers.Add(1)
	go func() { defer m.workers.Done(); fn() }()
}

func read(ctx context.Context, r io.Reader, out chan<- packet) {
	var buf [1024]byte
	for {
		n, err := r.Read(buf[:])
		if n > 0 {
			select {
			case out <- packet{data: append([]byte(nil), buf[:n]...)}:
			case <-ctx.Done():
				return
			}
		}
		if err != nil {
			select {
			case out <- packet{err: err}:
			case <-ctx.Done():
			}
			return
		}
	}
}

func (m *modem) write(b []byte) {
	if m.outputErr != nil || len(b) == 0 {
		return
	}
	n, err := m.terminal.Write(b)
	if n != len(b) && err == nil {
		err = io.ErrShortWrite
	}
	m.outputErr = err
}

func timer(t *time.Timer) <-chan time.Time {
	if t == nil {
		return nil
	}
	return t.C
}

func (m *modem) indicateRing() {
	if m.rings < 255 {
		m.rings++
	}
	m.report(ring)
	if m.auto > 0 && m.rings >= m.auto {
		m.answer()
		return
	}
	m.ring = time.NewTimer(m.cfg.RingInterval)
}

func (m *modem) clearOffer() {
	if m.ring != nil {
		m.ring.Stop()
	}
	m.ring, m.offer, m.rings = nil, nil, 0
}

func (m *modem) answer() {
	o := m.offer
	m.clearOffer()
	m.begin(o.Answer)
}

func (m *modem) begin(connect func(context.Context) (*Call, error)) {
	// Drive S7 in the command loop: a transport can need additional time
	// to tear down a cancelled attempt. Never deliver its stale result.
	pending, cancel := context.WithCancel(m.ctx)
	ch := make(chan result)
	m.setup, m.cancelSetup = ch, cancel
	m.setupDeadline = time.NewTimer(time.Duration(m.wait) * time.Second)
	m.start(func() {
		c, err := connect(pending)
		select {
		case ch <- result{c, err}:
		case <-pending.Done():
			if c != nil {
				c.Close()
			}
		}
	})
}

func (m *modem) endSetup() {
	m.cancelSetup()
	m.setupDeadline.Stop()
	m.cancelSetup, m.setup, m.setupDeadline = nil, nil, nil
}

func (m *modem) connected(c *Call) {
	ctx, cancel := context.WithCancel(m.ctx)
	rx, tx, fail := make(chan packet), make(chan []byte), make(chan error, 1)
	m.rx, m.tx, m.writeErr = rx, tx, fail
	m.call, m.cancelCall = c, cancel
	m.start(func() { read(ctx, c, rx) })
	m.start(func() {
		for {
			select {
			case <-ctx.Done():
				return
			case p := <-tx:
				n, err := c.Write(p)
				if n != len(p) && err == nil {
					err = io.ErrShortWrite
				}
				if err != nil {
					fail <- err
					return
				}
			}
		}
	})
	m.resume()
}

func (m *modem) resume() {
	m.online = true
	m.command = m.command[:0]
	m.overflow = false
	m.skipLF = false
	m.last = time.Now()
	m.report(connect)
	m.write(m.held)
	m.held = nil
}

func (m *modem) hangup() {
	if m.offer != nil {
		o := m.offer
		m.clearOffer()
		m.start(func() { o.Reject() })
	}
	if m.cancelSetup != nil {
		m.endSetup()
	}
	if m.call != nil {
		m.cancelCall()
		m.call.Close()
		m.cancelCall, m.call = nil, nil
		m.tx, m.rx, m.writeErr = nil, nil, nil
	}
	if m.escape != nil {
		m.escape.Stop()
	}
	m.online, m.pluses, m.escape = false, 0, nil
	m.outbound, m.held = nil, nil
}
