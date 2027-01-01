package sip_test

import (
	"context"
	"encoding/binary"
	"testing"
	"time"

	"github.com/emiago/diago"
	"github.com/emiago/diago/media"
	"github.com/emiago/sipgo"
	wire "github.com/emiago/sipgo/sip"

	bt "baudtone"
)

// Use a plain RTP peer so that a mistake in the event sender cannot be
// hidden by the same mistake in the receiver.
func TestTelephoneEventOffer(t *testing.T) {
	for _, mode := range []string{"audio only", "dynamic payload"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			server, port := endpoint(t)
			ua, err := sipgo.NewUA()
			if err != nil {
				t.Fatal(err)
			}
			defer ua.Close()
			codecs := []media.Codec{media.CodecAudioAlaw}
			const pt = 110
			if mode == "dynamic payload" {
				event := media.CodecTelephoneEvent8000
				event.PayloadType = pt
				codecs = append(codecs, event)
			}
			// This peer only originates calls. Let sipgo open the client socket
			// on INVITE instead of racing a background listener for the port.
			peer := diago.NewDiago(ua,
				diago.WithTransport(diago.Transport{Transport: "udp", BindHost: "127.0.0.1"}),
				diago.WithMediaConfig(diago.MediaConfig{Codecs: codecs}))
			target := wire.Uri{Scheme: "sip", User: "test", Host: "127.0.0.1", Port: port}
			type result struct {
				dialog *diago.DialogClientSession
				err    error
			}
			ready := make(chan result, 1)
			go func() {
				d, err := peer.Invite(ctx, target, diago.InviteOptions{})
				ready <- result{d, err}
			}()
			ring, err := server.WaitRing(ctx)
			if err != nil {
				t.Fatal(err)
			}
			call, err := ring.AnswerTones(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer call.Close()
			r := <-ready
			if r.err != nil {
				t.Fatal(r.err)
			}
			defer r.dialog.Close()
			defer r.dialog.Hangup(ctx)
			if mode == "audio only" {
				if err := call.SendDTMF(ctx, "#"); err != bt.ErrMode {
					t.Fatalf("send without negotiation: %v", err)
				}
				if _, err := call.ReadDTMF(ctx); err != bt.ErrMode {
					t.Fatalf("receive without negotiation: %v", err)
				}
				return
			}
			// Redundant ends count once. The second digit loses its start.
			w := r.dialog.Media().RTPPacketWriter
			for _, p := range [][]byte{{16, 138, 3, 32}, {5, 10, 0, 160}, {5, 138, 3, 32}, {5, 138, 3, 32}} {
				if _, err := w.WriteSamples(p, 0, false, pt); err != nil {
					t.Fatal(err)
				}
			}
			w.DelayTimestamp(1440)
			if _, err := w.WriteSamples([]byte{11, 138, 3, 32}, 0, false, pt); err != nil {
				t.Fatal(err)
			}
			for _, want := range []byte("5#") {
				if got, err := call.ReadDTMF(ctx); err != nil || got != want {
					t.Fatalf("received %q, want %q: %v", got, want, err)
				}
			}

			if err := call.SendDTMF(ctx, "00"); err != nil {
				t.Fatal(err)
			}
			reader := r.dialog.Media().RTPPacketReader
			if err := r.dialog.Media().MediaSession().StopRTP(1, time.Second); err != nil {
				t.Fatal(err)
			}
			buf := make([]byte, media.RTPBufSize)
			var onset, audioTS uint32
			for events := 0; events < 14; {
				n, err := reader.Read(buf)
				if err != nil {
					t.Fatal(err)
				}
				h := reader.PacketHeader
				if h.PayloadType == 8 {
					if n != 160 || h.Timestamp != audioTS {
						t.Fatalf("G.711 discontinuity: %d bytes at %d, want %d", n, h.Timestamp, audioTS)
					}
					audioTS += 160
					continue
				}
				i := events % 7
				if i == 0 {
					onset = audioTS
				}
				if h.PayloadType != pt || h.Timestamp != onset || h.Marker != (i == 0) ||
					n != 4 || buf[0] != 0 || (buf[1]&128 != 0) != (i >= 4) ||
					int(binary.BigEndian.Uint16(buf[2:4])) != min(i+1, 5)*160 {
					t.Fatalf("event packet %d: %+v %x", events, h, buf[:n])
				}
				events++
			}
		})
	}
}
