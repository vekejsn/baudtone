package sip

import (
	"context"
	"errors"
	"net"
	"sync/atomic"

	"github.com/emiago/diago"
	"github.com/emiago/diago/media"
	"github.com/emiago/sipgo"
	wire "github.com/emiago/sipgo/sip"

	bt "baudtone"
	"baudtone/stream"
)

// Dial sends INVITE to a complete sip: URI and waits for modem carrier.
func (p *Phone) Dial(ctx context.Context, uri string, cfg bt.Config) (*stream.Conn, error) {
	m, err := newModem(cfg, bt.Originate)
	if err != nil {
		return nil, err
	}
	a, err := p.dial(ctx, uri, false)
	if err != nil {
		m.Close()
		return nil, err
	}
	return p.connect(ctx, a, m)
}

func (p *Phone) dial(ctx context.Context, uri string, clearMode bool) (*audio, error) {
	target, err := p.target(uri)
	if err != nil {
		return nil, err
	}
	d, err := p.invite(ctx, target, clearMode, nil)
	if err != nil {
		return nil, err
	}
	return newAudio(d), nil
}

func (p *Phone) invite(ctx context.Context, target wire.Uri, clearMode bool, imageSDP []byte) (*diago.DialogClientSession, error) {
	ctx, release := p.callContext(ctx)
	defer release()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// SIP CANCEL requires a provisional response. Without one, sipgo
	// normally waits up to 32 seconds for the INVITE transaction to expire.
	// Stop retransmitting immediately on abort, but still cancel ringing calls.
	var provisional atomic.Bool
	setup, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	defer cancel(nil)
	stop := context.AfterFunc(ctx, func() {
		if provisional.Load() {
			cancel(ctx.Err())
		} else {
			cancel(sipgo.WaitAnswerForceCancelErr)
		}
	})
	defer stop()
	d, err := p.stack.NewDialog(target, diago.NewDialogOptions{})
	if err != nil {
		return nil, err
	}
	if clearMode {
		// Limit just this INVITE to transparent data, leaving the endpoint's
		// audio preferences intact for concurrent tone and modem calls.
		s, err := media.NewMediaSession(net.ParseIP(p.cfg.BindHost), 0)
		if err != nil {
			d.Close()
			return nil, err
		}
		s.Codecs = []media.Codec{clearCodec(97)}
		d.InitMediaSession(s, nil, nil)
	}
	opts := diago.InviteClientOptions{
		Username: p.cfg.Username, Password: p.cfg.Password,
		OnResponse: func(r *wire.Response) error {
			provisional.Store(r.IsProvisional())
			if r.IsSuccess() && imageSDP == nil && len(audioSDP(r)) == 0 {
				return bt.ErrMode
			}
			return nil
		},
	}
	if imageSDP != nil {
		// Diago's audio media builder only accepts RTP. Keep its dialog
		// routing, authentication and lifetime, using sipgo for image SDP.
		cli := d.DialogClientSession
		d.InviteRequest.AppendHeader(&d.UA.ContactHDR)
		d.InviteRequest.AppendHeader(wire.NewHeader("Content-Type", "application/sdp"))
		d.InviteRequest.SetBody(imageSDP)
		err = cli.Invite(setup)
		if err == nil {
			err = cli.WaitAnswer(setup, sipgo.AnswerOptions{Username: opts.Username, Password: opts.Password, OnResponse: opts.OnResponse})
		}
		if err == nil {
			err = cli.Ack(setup)
		}
	} else {
		err = d.Invite(setup, opts)
		if err == nil {
			err = d.Ack(setup)
		}
	}
	if err != nil {
		d.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var response *sipgo.ErrDialogResponse
		if errors.As(err, &response) && response.Res.StatusCode == wire.StatusNotAcceptableHere {
			return nil, errors.Join(bt.ErrMode, err)
		}
		return nil, err
	}
	return d, nil
}
