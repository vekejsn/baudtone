package sip

import (
	"fmt"
	"net"
	"slices"
	"testing"

	"github.com/emiago/diago/media"
	wire "github.com/emiago/sipgo/sip"
)

func TestAudioOffer(t *testing.T) {
	cfg := Config{Codecs: []string{"G726-24", "G722", "PCMU"}}
	codecs, err := cfg.audioCodecs()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, formats, attrs, want string
		pt                         byte
	}{
		{"dynamic", "0 119", "a=rtpmap:119 g726-24/8000\r\n", "G726-24", 119},
		{"implicit G722", "0 9", "", "G722", 9},
		{"wrong clock", "9 0", "a=rtpmap:9 G722/16000\r\n", "PCMU", 0},
		{"wrong packing", "119", "a=rtpmap:119 AAL2-G726-24/8000\r\n", "", 0},
		{"stereo", "119", "a=rtpmap:119 G726-24/8000/2\r\n", "", 0},
		{"conflicting static", "0", "a=rtpmap:0 PCMA/8000\r\n", "", 0},
		{"ambiguous", "119", "a=rtpmap:119 G726-24/8000\r\na=rtpmap:119 telephone-event/8000\r\n", "", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := wire.NewRequest(wire.INVITE, wire.Uri{})
			msg.SetBody([]byte("v=0\r\nm=audio 5000 RTP/AVP " + tc.formats + "\r\n" + tc.attrs))
			ring := Incoming{phone: &Phone{codecs: codecs}, offered: audioSDP(msg)}
			if got := ring.AudioCodec(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if tc.want != "" && ring.audioCodecs()[0].PayloadType != tc.pt {
				t.Fatalf("payload mapping changed: %+v", ring.audioCodecs())
			}
		})
	}
}

func TestMixedCaseAudioAnswer(t *testing.T) {
	session, err := media.NewMediaSession(net.ParseIP("127.0.0.1"), 0)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	session.Codecs, err = (Config{Codecs: []string{"G726-40"}}).audioCodecs()
	if err != nil {
		t.Fatal(err)
	}
	session.LocalSDP()
	answer := wire.NewResponse(200, "OK")
	answer.SetBody([]byte("v=0\r\no=- 99 1 IN IP4 127.0.0.1\r\ns=Test\r\nc=IN IP4 127.0.0.1\r\nt=0 0\r\n" +
		"m=audio 20000 RTP/AVP 113 101\r\na=rtpmap:113 g726-40/8000\r\na=rtpmap:101 Telephone-Event/8000\r\n"))
	if len(audioSDP(answer)) == 0 {
		t.Fatal("rejected SDP answer")
	}
	// Diago reparses the body after the OnResponse callback.
	if err := session.RemoteSDP(answer.Body()); err != nil {
		t.Fatal(err)
	}
	if got := session.CommonCodecs(); !slices.Equal(got, session.Codecs) {
		t.Fatalf("negotiated %v, want %v", got, session.Codecs)
	}
}

func TestG726Payloads(t *testing.T) {
	for _, rate := range []int{16, 24, 32, 40} {
		name := fmt.Sprintf("G726-%d", rate)
		c, err := newPacketCodec(name)
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := c.encode(nil, make([]int16, 160))
		if err != nil || len(encoded) != rate*20/8 {
			t.Fatalf("%s: %d bytes: %v", name, len(encoded), err)
		}
		if rate == 24 || rate == 40 {
			if _, err := c.decode(nil, encoded[1:]); err == nil {
				t.Fatalf("%s accepted a partial codeword", name)
			}
		}
		decoded, err := c.decode(nil, encoded)
		if err != nil || len(decoded) != 160 {
			t.Fatalf("%s: %d samples: %v", name, len(decoded), err)
		}
	}
}

func FuzzAudioMapping(f *testing.F) {
	f.Add(byte(17), byte(0), uint16(5000), byte(0xff))
	f.Fuzz(func(t *testing.T, number, profile byte, port uint16, lower byte) {
		names := [...]string{"G726-16", "G726-24", "G726-32", "G726-40"}
		name := names[int(profile)%len(names)]
		pt := 102 + number%26
		spelling := []byte(name)
		if lower&1 != 0 {
			spelling[0] = 'g'
		}
		msg := wire.NewRequest(wire.INVITE, wire.Uri{})
		msg.SetBody([]byte(fmt.Sprintf("v=0\r\nm=audio %d RTP/AVP 0 %d\r\na=rtpmap:%d %s/8000\r\n", max(port, 1), pt, pt, spelling)))
		local, err := (Config{Codecs: []string{name, "PCMU"}}).audioCodecs()
		if err != nil {
			t.Fatal(err)
		}
		ring := Incoming{phone: &Phone{codecs: local}, offered: audioSDP(msg)}
		if ring.AudioCodec() != name || ring.audioCodecs()[0].PayloadType != pt {
			t.Fatalf("mapping %d %s: %v", pt, name, ring.offered)
		}
	})
}

func BenchmarkPacketCodec(b *testing.B) {
	for _, name := range []string{"PCMA", "G722", "G726-40"} {
		b.Run(name, func(b *testing.B) {
			c, err := newPacketCodec(name)
			if err != nil {
				b.Fatal(err)
			}
			var pcm [160]int16
			var buf [160]byte
			for i := range pcm {
				pcm[i] = int16(i*211 - 16000)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				payload, err := c.encode(buf[:0], pcm[:])
				if err != nil {
					b.Fatal(err)
				}
				if _, err := c.decode(pcm[:0], payload); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
