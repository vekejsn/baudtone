package sip

import (
	"context"
	"errors"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/emiago/diago"
	"github.com/emiago/diago/media"
	"github.com/emiago/diago/media/sdp"
	"github.com/emiago/sipgo"
	wire "github.com/emiago/sipgo/sip"

	bt "baudtone"
	"baudtone/dsp"
)

var ErrOfferPending = errors.New("sip: codec negotiation already in progress")

// Keep the RTP socket, 8 kHz clock, SSRC and event channel alive during a
// codec change. Diago's default re-INVITE handler replaces the RTP session.
func (p *Phone) inDialog(next sipgo.RequestHandler) sipgo.RequestHandler {
	return func(req *wire.Request, tx wire.ServerTransaction) {
		if req.Method != wire.INVITE && req.Method != wire.ACK {
			next(req, tx)
			return
		}
		id, err := wire.DialogIDFromRequestUAS(req)
		if err != nil {
			next(req, tx)
			return
		}
		v, found := p.calls.Load(id)
		if !found {
			id, _ = wire.DialogIDFromRequestUAC(req)
			v, found = p.calls.Load(id)
		}
		if !found {
			if req.Method == wire.INVITE {
				// Don't let Diago replace a bearer or an unfinished session.
				rejectOffer(req, tx, wire.StatusCallTransactionDoesNotExists, "No active audio dialog")
			} else {
				next(req, tx)
			}
			return
		}
		a := v.(*audio)
		if req.Method == wire.INVITE {
			a.answerOffer(req, tx)
		} else if seq := req.CSeq(); seq != nil {
			if ack, ok := a.acks.LoadAndDelete(seq.SeqNo); ok {
				close(ack.(chan struct{}))
			}
		}
	}
}

func (a *audio) sameTransport(msg wire.Message) bool {
	sd := sdp.SessionDescription{}
	if sdp.Unmarshal(msg.Body(), &sd) != nil || sd.MediaDirection() != sdp.ModeSendrecv {
		return false
	}
	md, err := sd.MediaDescription("audio")
	if err != nil {
		return false
	}
	ci, err := sd.ConnectionInformation()
	remote := a.dialog.Media().MediaSession().Raddr
	return err == nil && remote.IP.Equal(ci.IP) && md.Port == remote.Port
}

func (a *audio) localSDP(codecs []media.Codec) []byte {
	a.local.Codecs = codecs
	return a.local.LocalSDP()
}

func (a *audio) answerOffer(req *wire.Request, tx wire.ServerTransaction) {
	if !a.offer.TryLock() {
		rejectOffer(req, tx, wire.StatusRequestPending, "Request Pending")
		return
	}
	d := a.dialog.DialogSIP()
	if req.CSeq() == nil || d.ReadRequest(req, tx) != nil {
		a.offer.Unlock()
		rejectOffer(req, tx, 400, "Bad Request")
		return
	}
	i := Incoming{phone: a.phone, offered: audioSDP(req)}
	codecs := i.audioCodecs()
	if len(codecs) == 0 || !a.sameTransport(req) || !a.supportsPayload(codecs[0]) ||
		(a.events != nil && (len(codecs) < 2 || codecs[1].PayloadType != a.events.pt)) {
		a.offer.Unlock()
		rejectOffer(req, tx, wire.StatusNotAcceptableHere, "Not Acceptable Here")
		return
	}
	if a.events == nil {
		codecs = codecs[:1]
	}
	contact := d.InviteRequest.Contact()
	if _, server := a.dialog.(*diago.DialogServerSession); server {
		contact = d.InviteResponse.Contact()
	}
	res := wire.NewResponseFromRequest(req, 200, "OK", a.localSDP(codecs))
	res.AppendHeader(contact.Clone())
	res.AppendHeader(wire.NewHeader("Content-Type", "application/sdp"))
	previous := a.format.Load()
	if err := a.setFormat(codecs[0]); err != nil {
		a.offer.Unlock()
		rejectOffer(req, tx, wire.StatusNotAcceptableHere, "Not Acceptable Here")
		return
	}
	seq := req.CSeq().SeqNo
	ack := make(chan struct{})
	a.acks.Store(seq, ack)
	defer a.acks.CompareAndDelete(seq, ack)
	err := tx.Respond(res)
	if err != nil && previous != a.format.Load() {
		a.format.Store(previous)
		a.queue.mu.Lock()
		a.queue.stats.CodecChanges--
		a.queue.mu.Unlock()
	}
	a.offer.Unlock()
	if err != nil {
		return
	}
	// A UDP 2xx is retransmitted by the dialog, not the transaction.
	// The ACK has its own Via branch and arrives via inDialog.
	interval := wire.T1
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ack:
			return
		case <-tx.Done():
		case <-a.closed:
			return
		case <-timer.C:
			if tx.Respond(res) == nil {
				interval = min(2*interval, wire.T2)
				timer.Reset(interval)
				continue
			}
		}
		// The peer may still be using the old codec. An ACK racing the
		// final timeout removes its entry before closing the channel.
		if a.acks.CompareAndDelete(seq, ack) {
			a.Close()
		}
		return
	}
}

// For non-2xx final replies the ACK belongs to this server transaction,
// not the dialog. Let retransmissions finish without holding the offer lock.
func rejectOffer(req *wire.Request, tx wire.ServerTransaction, code int, reason string) {
	if tx.Respond(wire.NewResponseFromRequest(req, code, reason, nil)) == nil {
		select {
		case <-tx.Acks():
		case <-tx.Done():
		}
	}
}

func (a *audio) supportsPayload(codec media.Codec) bool {
	return slices.Contains(a.dialog.Media().MediaSession().Codecs, codec)
}

type offerDialog interface {
	RemoteContact() *wire.ContactHeader
	TransactionRequest(context.Context, *wire.Request) (wire.ClientTransaction, error)
	WriteRequest(*wire.Request) error
}

// A non-nil transaction means the offer went out, even on timeout. Keep
// completed transactions alive for sipgo's UDP retransmission timers.
func sendOffer(ctx context.Context, d offerDialog, req *wire.Request) (wire.ClientTransaction, *wire.Response, error) {
	tx, err := d.TransactionRequest(ctx, req)
	if err != nil {
		return nil, nil, err
	}
	for {
		select {
		case res := <-tx.Responses():
			if !res.IsProvisional() {
				return tx, res, nil
			}
		case <-tx.Done():
			return tx, nil, errors.Join(net.ErrClosed, tx.Err())
		case <-ctx.Done():
			tx.Terminate()
			return tx, nil, ctx.Err()
		}
	}
}

func (a *audio) Renegotiate(ctx context.Context, codec string) error {
	list, err := (Config{Codecs: []string{codec}}).audioCodecs()
	if err != nil {
		return err
	}
	if !slices.Contains(a.phone.codecs, list[0]) {
		return bt.ErrMode
	}
	return a.requestCodecs(ctx, list[:1])
}

func (a *audio) requestCodecs(ctx context.Context, codecs []media.Codec) error {
	if !a.offer.TryLock() {
		return ErrOfferPending
	}
	defer a.offer.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.dialog.Context().Err() != nil {
		return net.ErrClosed
	}
	if codecs[0].Name == a.AudioCodec() {
		return nil
	}
	d := a.dialog.(offerDialog)
	peer := d.RemoteContact()
	if peer == nil {
		return bt.ErrMode
	}
	if a.events != nil {
		event := media.CodecTelephoneEvent8000
		event.PayloadType = a.events.pt
		for _, c := range codecs {
			if c.PayloadType == event.PayloadType {
				return bt.ErrMode
			}
		}
		codecs = append(codecs, event)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(a.dialog.Context(), cancel)
	defer stop()
	req := wire.NewRequest(wire.INVITE, peer.Address)
	req.AppendHeader(wire.NewHeader("Content-Type", "application/sdp"))
	req.SetBody(a.localSDP(codecs))
	tx, res, err := sendOffer(ctx, d, req)
	if tx == nil {
		return err
	}
	if res != nil && !res.IsSuccess() {
		err = &sipgo.ErrDialogResponse{Res: res}
		switch res.StatusCode {
		case wire.StatusNotAcceptableHere:
			return errors.Join(bt.ErrMode, err)
		case wire.StatusRequestPending:
			return errors.Join(ErrOfferPending, err)
		}
		return err
	}
	// Only an explicit rejection guarantees the peer kept the old codec.
	// A lost answer, failed ACK or unusable 2xx leaves media ambiguous.
	if err == nil {
		err = a.acceptAnswer(d, tx, res, peer, codecs)
	}
	if err != nil {
		a.Close()
	}
	return err
}

func (a *audio) acceptAnswer(d offerDialog, tx wire.ClientTransaction, res *wire.Response, peer *wire.ContactHeader, codecs []media.Codec) error {
	if res.Contact() != nil {
		peer = res.Contact()
	}
	ack := wire.NewRequest(wire.ACK, peer.Address)
	if err := d.WriteRequest(ack); err != nil {
		return err
	}
	// Reuse the original routing and CSeq, even after subsequent offers.
	transport := a.phone.ua.TransportLayer()
	tx.OnRetransmission(func(repeat *wire.Response) {
		if repeat.IsSuccess() {
			transport.WriteMsg(ack.Clone())
		}
	})
	answer := audioSDP(res)
	selected, ok := media.CodecAudioFromList(answer)
	if !ok || !slices.Contains(codecs, selected) || !a.sameTransport(res) {
		return bt.ErrMode
	}
	if a.events != nil {
		if e, ok := telephoneCodec(answer); !ok || e.PayloadType != a.events.pt {
			return bt.ErrMode
		}
	}
	return a.setFormat(selected)
}

// A sustained fax CNG, CED/ANS or modem answering tone is a reason to
// prefer G.711. Do not trigger on an isolated spectral peak or silence.
type lineDetector struct {
	bins  [4]dsp.Correlator
	power float64
	run   [4]int
}

func newLineDetector() *lineDetector {
	d := new(lineDetector)
	for i, hz := range [...]int{1100, 2100, 2225, 2250} {
		d.bins[i] = dsp.NewCorrelator(8000, hz, 80)
	}
	return d
}

func (d *lineDetector) detect(pcm []int16) bool {
	for _, sample := range pcm {
		x := float64(sample)
		d.power += .025 * (x*x - d.power)
		for i := range d.bins {
			if d.bins[i].Push(x) > max(1e4, .65*d.power) {
				d.run[i]++
				if d.run[i] >= 1200 {
					return true
				}
			} else {
				d.run[i] = 0
			}
		}
	}
	return false
}

func (a *audio) switchToG711() {
	if strings.HasPrefix(a.AudioCodec(), "PCM") {
		return
	}
	var list []media.Codec
	for _, c := range a.phone.codecs {
		if c.Name == "PCMA" || c.Name == "PCMU" {
			list = append(list, c)
		}
	}
	if len(list) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(a.dialog.Context(), 4*time.Second)
	defer cancel()
	if err := a.requestCodecs(ctx, list); err != nil {
		a.queue.mu.Lock()
		a.queue.stats.SwitchFailures++
		a.queue.mu.Unlock()
	}
}
