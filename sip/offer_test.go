package sip

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/emiago/diago"
	wire "github.com/emiago/sipgo/sip"
)

// Consume the successful re-INVITE reply before the negotiation sees it.
// Cancel only once the peer has committed, independent of scheduler timing.
type lostAnswerDialog struct {
	*diago.DialogClientSession
	cancel context.CancelFunc
}

func (d lostAnswerDialog) TransactionRequest(ctx context.Context, req *wire.Request) (wire.ClientTransaction, error) {
	tx, err := d.DialogClientSession.TransactionRequest(ctx, req)
	if err != nil {
		return nil, err
	}
	for {
		select {
		case res := <-tx.Responses():
			if res.IsProvisional() {
				continue
			}
			d.cancel()
			return tx, nil
		case <-ctx.Done():
			tx.Terminate()
			return nil, ctx.Err()
		case <-tx.Done():
			return nil, errors.New("re-INVITE ended before response")
		}
	}
}

func TestLostCodecAnswerClosesCall(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	caller, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer caller.Close()
	server, err := New(Config{})
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	answered := make(chan error, 1)
	var peer *ToneCall
	go func() {
		var err error
		ring, err := server.WaitRing(ctx)
		if err == nil {
			peer, err = ring.AnswerTones(ctx)
		}
		answered <- err
	}()
	a, err := caller.dial(ctx, "sip:test@"+server.listener.LocalAddr().String(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if err := <-answered; err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	offer, cancel := context.WithCancel(ctx)
	defer cancel()
	a.dialog = lostAnswerDialog{a.dialog.(*diago.DialogClientSession), cancel}
	if _, err := caller.startAudio(a); err != nil {
		t.Fatal(err)
	}
	if err := a.Renegotiate(offer, "PCMU"); !errors.Is(err, context.Canceled) {
		t.Fatalf("lost response: %v", err)
	}
	if peer.AudioCodec() != "PCMU" {
		t.Fatal("peer did not accept the switch")
	}
	for _, closed := range []<-chan struct{}{a.closed, peer.Done()} {
		select {
		case <-closed:
		case <-ctx.Done():
			t.Fatal("call remained active after losing the codec answer")
		}
	}
}
