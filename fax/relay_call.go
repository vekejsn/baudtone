package fax

import (
	"context"
	"io"
	"sync"
	"time"

	bt "baudtone"
	"baudtone/t38"
)

// RelayDialer opens an outgoing T.38 call with negotiated UDPTL parameters.
type RelayDialer interface {
	DialT38(context.Context, string) (t38.Transport, error)
}

// RelayListener answers one T.38 call with negotiated UDPTL parameters.
type RelayListener interface {
	AcceptT38(context.Context) (t38.Transport, error)
}

// SendT38 sends a TIFF using an initial SIP image offer and UDPTL.
func SendT38(ctx context.Context, phone RelayDialer, uri, path string) error {
	return Config{}.SendT38(ctx, phone, uri, path)
}

// SendT38 is the direct T.38 equivalent of [Config.Send].
func (c Config) SendT38(ctx context.Context, phone RelayDialer, uri, path string) error {
	s, err := c.load(path)
	if err != nil {
		return err
	}
	conn, err := phone.DialT38(ctx, uri)
	if err != nil {
		return err
	}
	return s.RunT38(ctx, conn)
}

// ReceiveT38 answers one image offer and saves the confirmed pages.
func ReceiveT38(ctx context.Context, phone RelayListener, path string) error {
	return Config{}.ReceiveT38(ctx, phone, path)
}

// ReceiveT38 is the direct T.38 equivalent of [Config.Receive].
func (c Config) ReceiveT38(ctx context.Context, phone RelayListener, path string) error {
	return c.receiveFile(path, func(s *Session) error {
		conn, err := phone.AcceptT38(ctx)
		if err != nil {
			return err
		}
		return s.RunT38(ctx, conn)
	})
}

// RunT38 owns the transport until completion, cancellation or error.
// One goroutine reads complete datagrams; all T.30 state stays on the
// calling goroutine, including the 20 ms timer.
func (s *Session) RunT38(ctx context.Context, conn t38.Transport) error {
	p := conn.Parameters()
	if p.MaxBitRate < 0 || p.MaxBitRate > 14400 || p.MaxBitRate%2400 != 0 || p.MaxDatagram != 0 && p.MaxDatagram < 48 {
		conn.Close()
		return bt.ErrConfig
	}
	t, err := s.T38(p.Version)
	if err != nil {
		conn.Close()
		return err
	}
	if p.MaxBitRate > 0 && (s.config.MaxBitRate == 0 || p.MaxBitRate < s.config.MaxBitRate) {
		s.config.MaxBitRate = p.MaxBitRate
		if !s.sender {
			// A DIS capability bit advertises a whole family.
			switch p.MaxBitRate {
			case 12000:
				s.config.MaxBitRate = 9600
			case 7200:
				s.config.MaxBitRate = 4800
			}
		}
	}
	type datagram struct {
		buf [t38.MaxDatagram + 1]byte
		n   int
		err error
	}
	in := make(chan datagram, 8)
	stop := make(chan struct{})
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		var d datagram
		for {
			d.n, d.err = conn.Read(d.buf[:])
			select {
			case <-stop:
				return
			case in <- d:
			}
			if d.err != nil {
				return
			}
		}
	}()
	closeConn := sync.OnceFunc(func() { conn.Close() })
	cancelClose := context.AfterFunc(ctx, closeConn)
	defer func() { cancelClose(); close(stop); closeConn(); <-stopped }()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	tx := t38.Encoder{MaxSize: p.MaxDatagram}
	var rx t38.Decoder
	for !s.Done() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case d := <-in:
			if d.err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if s.state == finish {
					s.enter(done)
					return nil
				}
				return d.err
			}
			// Invalid datagrams are erasures; the following datagram may
			// contain an intact redundant copy.
			rx.Decode(d.buf[:d.n], func(ifp []byte, gap int) {
				_ = t.ReceiveIFP(ifp, gap)
			})
		case <-tick.C:
			if ifp := t.Tick(); len(ifp) > 0 {
				b, err := tx.Encode(ifp)
				if err != nil {
					return err
				}
				n, err := conn.Write(b)
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if err != nil {
					return err
				}
				if n != len(b) {
					return io.ErrShortWrite
				}
			}
		}
	}
	return s.Err()
}
