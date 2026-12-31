package simulation

import (
	"context"
	"errors"
	"time"

	bt "baudtone"
)

// Call uses two fresh byte-mode modems. Run borrows them and the line.
// Payload and Reply are sent concurrently once both carriers are up.
type Call struct {
	Originator, Answerer bt.Modem
	Line                 *Line
	Payload, Reply       []byte
	Timeout              time.Duration // simulated time; zero defaults to 30 seconds
}

type Result struct {
	ReceivedByOriginator, ReceivedByAnswerer []byte
	Duration                                 time.Duration
}

var ErrTimeout = errors.New("simulation: simulated time limit exceeded")

// Run advances both directions in lockstep without sleeping. Compare returned
// bytes against the payloads to measure corruption; partial results survive errors.
func Run(ctx context.Context, call Call) (result Result, err error) {
	a, b, l := call.Originator, call.Answerer, call.Line
	if a == nil || b == nil || l == nil || call.Timeout < 0 {
		return result, bt.ErrConfig
	}
	rate := l.a.c.SampleRate
	ac, bc := a.Config(), b.Config()
	if ac.SampleRate != rate || bc.SampleRate != rate || ac.RawBits || bc.RawBits ||
		ac.Role != bt.Originate || bc.Role != bt.Answer || a.State() != bt.Idle || b.State() != bt.Idle {
		return result, bt.ErrConfig
	}
	if call.Timeout == 0 {
		call.Timeout = 30 * time.Second
	}
	limit := int64(call.Timeout/time.Second)*int64(rate) + int64(call.Timeout%time.Second)*int64(rate)/1e9
	// A V.32bis decision can deliver six bits at once. Allow at most one
	// symbol per available queue slot, even for the shortest serial frame.
	block := min(rate/50, rate/2400*min(ac.BufferSize, bc.BufferSize, 100))
	x, y := make([]int16, block), make([]int16, block)
	buf := make([]byte, block)
	if ac.Link != bt.NoLink || bc.Link != bt.NoLink {
		// One LAPM frame can release a full buffer of decompressed bytes.
		buf = make([]byte, 8192)
	}
	result.ReceivedByOriginator = make([]byte, 0, len(call.Reply))
	result.ReceivedByAnswerer = make([]byte, 0, len(call.Payload))
	queue := func(m bt.Modem, p *[]byte) error {
		if len(*p) == 0 {
			return nil
		}
		n, e := m.Write(*p)
		*p = (*p)[n:]
		if e == bt.ErrFull {
			return nil
		}
		return e
	}
	receive := func(m bt.Modem, pcm []int16, dst *[]byte) error {
		e := m.Receive(pcm)
		n, readErr := m.ReadAvailable(buf)
		*dst = append(*dst, buf[:n]...)
		if e != nil {
			return e
		}
		return readErr
	}
	var samples, finish int64
	defer func() {
		result.Duration = time.Duration(samples/int64(rate))*time.Second + time.Duration(samples%int64(rate))*time.Second/time.Duration(rate)
	}()
	for samples < limit {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if a.Carrier() && b.Carrier() {
			if err := queue(a, &call.Payload); err != nil {
				return result, err
			}
			if err := queue(b, &call.Reply); err != nil {
				return result, err
			}
			if finish == 0 && len(call.Payload)+len(call.Reply) == 0 && a.TxIdle() && b.TxIdle() {
				// Flush the elastic delays, filters and last receive decision.
				finish = samples + int64(max(l.a.offset, l.b.offset)) + int64(rate/10)
			}
		}
		n := min(int64(block), limit-samples)
		if err := a.Transmit(x[:n]); err != nil {
			return result, err
		}
		if err := b.Transmit(y[:n]); err != nil {
			return result, err
		}
		l.Process(x[:n], y[:n])
		samples += n
		if err := receive(a, x[:n], &result.ReceivedByOriginator); err != nil {
			return result, err
		}
		if err := receive(b, y[:n], &result.ReceivedByAnswerer); err != nil {
			return result, err
		}
		if finish != 0 && samples >= finish {
			return result, nil
		}
	}
	return result, ErrTimeout
}
