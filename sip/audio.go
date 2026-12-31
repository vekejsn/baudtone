package sip

import (
	"context"

	bt "baudtone"
)

// DialAudio opens 8 kHz PCM over negotiated RTP without a modem or tone pump.
// Write 160 samples per call and use a single reader and a single writer.
func (p *Phone) DialAudio(ctx context.Context, uri string) (bt.Audio, error) {
	a, err := p.dial(ctx, uri, false)
	if err != nil {
		return nil, err
	}
	return p.startAudio(a)
}

// AcceptAudio answers the next call without waiting for a data carrier.
func (p *Phone) AcceptAudio(ctx context.Context) (bt.Audio, error) {
	i, err := p.WaitRing(ctx)
	if err != nil {
		return nil, err
	}
	return i.AnswerAudio(ctx)
}

// AnswerAudio opens this offer as 8 kHz PCM over negotiated RTP.
func (i *Incoming) AnswerAudio(ctx context.Context) (bt.Audio, error) {
	if err := i.pickup(ctx, i.audioCodecs()); err != nil {
		return nil, err
	}
	return i.phone.startAudio(i.audio)
}

func (p *Phone) startAudio(a *audio) (bt.Audio, error) {
	if err := a.open(); err != nil {
		a.Close()
		return nil, err
	}
	a.watch(p)
	return a, nil
}
