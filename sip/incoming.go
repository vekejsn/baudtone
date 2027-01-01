package sip

import (
	"context"
	"errors"
	"net"
	"sync/atomic"

	"github.com/emiago/diago"
	"github.com/emiago/diago/media"
	wire "github.com/emiago/sipgo/sip"

	bt "baudtone"
	"baudtone/stream"
)

// Incoming represents a ringing, unanswered SIP call. Answer or Reject it once.
type Incoming struct {
	phone   *Phone
	dialog  *diago.DialogServerSession
	audio   *audio
	offered []media.Codec
	claimed atomic.Bool
}

func (i *Incoming) Done() <-chan struct{} { return i.dialog.Context().Done() }

// Caller and Called return the original From and To URI users. They are
// signaling metadata, not authenticated terminal identities.
func (i *Incoming) Caller() string { return i.dialog.FromUser() }
func (i *Incoming) Called() string { return i.dialog.ToUser() }

// Recipient is the Request-URI user, which can differ from Called after routing.
func (i *Incoming) Recipient() string { return i.dialog.InviteRequest.Recipient.User }

// Reject declines the call with SIP 486 Busy Here.
func (i *Incoming) Reject() error {
	if !i.claimed.CompareAndSwap(false, true) {
		return net.ErrClosed
	}
	defer close(i.audio.closed)
	if i.dialog.Context().Err() != nil {
		return net.ErrClosed
	}
	return i.dialog.Respond(wire.StatusBusyHere, "Busy Here", nil)
}

// WaitRing returns the next call without answering or opening the media path.
func (p *Phone) WaitRing(ctx context.Context) (*Incoming, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-p.ctx.Done():
		return nil, net.ErrClosed
	case i := <-p.incoming:
		return i, nil
	}
}

// Answer accepts this specific call and waits for modem carrier acquisition.
func (i *Incoming) Answer(ctx context.Context, cfg bt.Config) (*stream.Conn, error) {
	m, err := newModem(cfg, bt.Answer)
	if err != nil {
		i.Reject()
		return nil, err
	}
	return i.answer(ctx, m)
}

func (i *Incoming) answer(ctx context.Context, m bt.Modem) (*stream.Conn, error) {
	if err := i.pickup(ctx, i.audioCodecs()); err != nil {
		m.Close()
		return nil, err
	}
	return i.phone.connect(ctx, i.audio, m)
}

// claim reserves the offer for a single answer. The owner must release
// the incoming handler on failure or hand it off to the established call.
func (i *Incoming) claim(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		i.Reject()
		return err
	}
	if !i.claimed.CompareAndSwap(false, true) {
		return net.ErrClosed
	}
	if i.dialog.Context().Err() != nil || i.phone.ctx.Err() != nil {
		close(i.audio.closed)
		return net.ErrClosed
	}
	return nil
}

func (i *Incoming) decline(code int, reason string, cause error) error {
	defer close(i.audio.closed)
	return errors.Join(cause, i.dialog.Respond(code, reason, nil))
}

func (i *Incoming) pickup(ctx context.Context, codecs []media.Codec) error {
	if err := i.claim(ctx); err != nil {
		return err
	}
	if len(codecs) == 0 {
		return i.decline(wire.StatusNotAcceptableHere, "Not Acceptable Here", bt.ErrMode)
	}
	if err := i.dialog.AnswerOptions(diago.AnswerOptions{Codecs: codecs}); err != nil {
		close(i.audio.closed)
		return err
	}
	return nil
}
