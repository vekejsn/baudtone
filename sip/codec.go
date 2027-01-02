package sip

import (
	"bytes"
	"encoding/binary"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/emiago/diago/media"
	"github.com/emiago/diago/media/sdp"
	wire "github.com/emiago/sipgo/sip"

	bt "baudtone"
	"baudtone/codec/g711"
	"baudtone/codec/g722"
	"baudtone/codec/g726"
)

// Payload types in this table are for our offers. In an answer we reuse
// the offerer's dynamic mapping. All profiles use the 8 kHz RTP clock.
var audioProfiles = map[string]struct {
	pt   byte
	rate int
}{
	"PCMA":    {8, 64000},
	"PCMU":    {0, 64000},
	"G722":    {9, 64000},
	"G726-16": {110, 16000},
	"G726-24": {111, 24000},
	"G726-32": {112, 32000},
	"G726-40": {113, 40000},
	"L16":     {114, 128000},
}

func (c Config) audioCodecs() ([]media.Codec, error) {
	names := c.Codecs
	if names == nil {
		names = []string{"PCMA", "PCMU"}
		if c.MuLaw {
			names[0], names[1] = names[1], names[0]
		}
	}
	if len(names) == 0 || len(names) > len(audioProfiles) {
		return nil, bt.ErrConfig
	}
	codecs := make([]media.Codec, 0, len(names)+1)
	var seen [128]bool
	for _, name := range names {
		name = strings.ToUpper(strings.TrimSpace(name))
		if name == "G722-64" {
			name = "G722"
		}
		p, ok := audioProfiles[name]
		if !ok || seen[p.pt] {
			return nil, bt.ErrConfig
		}
		seen[p.pt] = true
		codecs = append(codecs, media.Codec{Name: name, PayloadType: p.pt,
			SampleRate: 8000, NumChannels: 1, SampleDur: 20 * time.Millisecond})
	}
	return append(codecs, media.CodecTelephoneEvent8000), nil
}

// Diago reparses the message and compares entire codecs case-sensitively.
// Normalize only the encoding token, leaving payloads and parameters intact.
func normalizeRTPMaps(msg wire.Message) {
	lines := strings.Split(string(msg.Body()), "\n")
	changed := false
	for i, line := range lines {
		if !strings.HasPrefix(line, "a=rtpmap:") {
			continue
		}
		prefix, encoding, _ := strings.Cut(line, " ")
		name, params, ok := strings.Cut(encoding, "/")
		if !ok {
			continue
		}
		canonical := strings.ToUpper(name)
		if canonical == "TELEPHONE-EVENT" {
			canonical = "telephone-event"
		} else if _, known := audioProfiles[canonical]; !known && canonical != "CLEARMODE" {
			continue
		}
		if name != canonical {
			lines[i] = prefix + " " + canonical + "/" + params
			changed = true
		}
	}
	if changed {
		msg.SetBody([]byte(strings.Join(lines, "\n")))
	}
}

// Inspect the SDP before handing it to Diago. It emits one entry per
// matching rtpmap, so a payload number must have only one mapping.
func audioSDP(msg wire.Message) []media.Codec {
	normalizeRTPMaps(msg)
	sd := sdp.SessionDescription{}
	if sdp.Unmarshal(msg.Body(), &sd) != nil {
		return nil
	}
	md, err := sd.MediaDescription("audio")
	if err != nil || md.Port <= 0 || md.Port > 65535 || md.Proto != "RTP/AVP" {
		return nil
	}
	attrs := sd.Values("a")
	seen := make(map[string]bool)
	for _, a := range attrs {
		mapping, ok := strings.CutPrefix(a, "rtpmap:")
		if !ok {
			continue
		}
		pt, encoding, _ := strings.Cut(mapping, " ")
		if seen[pt] {
			return nil
		}
		seen[pt] = true
		// Diago assumes static G.711 mappings even if explicitly contradicted.
		if pt == "0" || pt == "8" {
			want := "PCMU/8000"
			if pt == "8" {
				want = "PCMA/8000"
			}
			if !strings.EqualFold(strings.TrimSuffix(strings.TrimSpace(encoding), "/1"), want) {
				return nil
			}
		}
	}
	// Static G.722 is legal without rtpmap. Diago needs an explicit
	// mapping for PT 9, with an 8 kHz RTP clock even for wideband audio.
	if !seen["9"] && slices.Contains(md.Formats, "9") {
		const mapping = "rtpmap:9 G722/8000"
		attrs = append(attrs, mapping)
		body := bytes.Clone(bytes.TrimRight(msg.Body(), "\r\n"))
		msg.SetBody(append(body, "\r\na="+mapping+"\r\n"...))
	}
	codecs := make([]media.Codec, len(md.Formats))
	n, err := media.CodecsFromSDPRead(md.Formats, attrs, codecs)
	if err != nil {
		return nil
	}
	return codecs[:n]
}

func (i *Incoming) audioCodecs() []media.Codec {
	for _, local := range i.phone.codecs {
		if local.Name == "telephone-event" {
			continue
		}
		for _, remote := range i.offered {
			if !strings.EqualFold(remote.Name, local.Name) || remote.SampleRate != 8000 || remote.NumChannels != 1 {
				continue
			}
			// Diago reserves PT 96 and 101 for Opus and telephone-event
			// when generating SDP. Never answer with a conflicting mapping.
			pt := remote.PayloadType
			if pt != local.PayloadType && (pt < 97 || pt > 127 || pt == 101) {
				continue
			}
			answer := []media.Codec{remote}
			if event, ok := telephoneCodec(i.offered); ok && event.PayloadType != pt {
				answer = append(answer, event)
			}
			return answer
		}
	}
	return nil
}

// AudioCodec reports the preferred common audio codec before answering,
// or an empty string if no configured audio profile matches this offer.
func (i *Incoming) AudioCodec() string {
	if codecs := i.audioCodecs(); len(codecs) > 0 {
		return strings.ToUpper(codecs[0].Name)
	}
	return ""
}

// Each call owns independent encoder and decoder histories. The two
// callbacks run concurrently and keep their state across RTP packets.
type packetCodec struct {
	encode func([]byte, []int16) ([]byte, error)
	decode func([]int16, []byte) ([]int16, error)
}

// G.711 is stateless. Share the byte-to-PCM tables and keep the encoder
// calls direct so the compiler can inline them in the packet loops.
func pcmDecoder(decode func(byte) int16) func([]int16, []byte) ([]int16, error) {
	var table [256]int16
	for i := range table {
		table[i] = decode(byte(i))
	}
	return func(dst []int16, src []byte) ([]int16, error) {
		dst = slices.Grow(dst, len(src))
		for _, x := range src {
			dst = append(dst, table[x])
		}
		return dst, nil
	}
}

var pcma = packetCodec{
	encode: func(dst []byte, src []int16) ([]byte, error) {
		for _, x := range src {
			dst = append(dst, g711.EncodeA(x))
		}
		return dst, nil
	},
	decode: pcmDecoder(g711.DecodeA),
}

var pcmu = packetCodec{
	encode: func(dst []byte, src []int16) ([]byte, error) {
		for _, x := range src {
			dst = append(dst, g711.EncodeMu(x))
		}
		return dst, nil
	},
	decode: pcmDecoder(g711.DecodeMu),
}

// RFC 3551 §4.5.11: signed linear samples, most significant octet first.
var l16 = packetCodec{
	encode: func(dst []byte, src []int16) ([]byte, error) {
		dst = slices.Grow(dst, 2*len(src))
		for _, x := range src {
			dst = binary.BigEndian.AppendUint16(dst, uint16(x))
		}
		return dst, nil
	},
	decode: func(dst []int16, src []byte) ([]int16, error) {
		if len(src)%2 != 0 {
			return nil, io.ErrUnexpectedEOF
		}
		dst = slices.Grow(dst, len(src)/2)
		for len(src) > 0 {
			dst = append(dst, int16(binary.BigEndian.Uint16(src)))
			src = src[2:]
		}
		return dst, nil
	},
}

func octetCodec(encode func(int16) byte, decode func(byte) int16) packetCodec {
	return packetCodec{
		encode: func(dst []byte, src []int16) ([]byte, error) {
			for _, x := range src {
				dst = append(dst, encode(x))
			}
			return dst, nil
		},
		decode: func(dst []int16, src []byte) ([]int16, error) {
			for _, x := range src {
				dst = append(dst, decode(x))
			}
			return dst, nil
		},
	}
}

func newPacketCodec(name string) (packetCodec, error) {
	switch name {
	case "PCMA":
		return pcma, nil
	case "PCMU":
		return pcmu, nil
	case "L16":
		return l16, nil
	case "G722":
		// The modem interface is 8 kHz. Send an idle upper band and
		// recover only the low band when receiving a wideband stream.
		enc, _ := g722.NewEncoder(64000)
		dec, _ := g722.NewDecoder(64000)
		return octetCodec(enc.EncodeLow, dec.DecodeLow), nil
	}
	p, ok := audioProfiles[name]
	if !ok {
		return packetCodec{}, bt.ErrMode
	}
	enc, err := g726.NewEncoder(p.rate)
	if err != nil {
		return packetCodec{}, err
	}
	dec, _ := g726.NewDecoder(p.rate)
	return packetCodec{enc.Encode, dec.Decode}, nil
}
