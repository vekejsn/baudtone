// Package t38 encodes T.38 Internet Facsimile Protocol messages and
// redundant UDPTL datagrams. It has no sockets or timers of its own.
//
// Use one [Encoder] and one [Decoder] per call. The encoder wraps outgoing
// IFP messages in UDPTL. The decoder recovers redundant copies and delivers
// ordered messages to the application. For a Group 3 terminal, connect them
// to Terminal.Tick and Terminal.ReceiveIFP in baudtone/fax.
package t38

import (
	"encoding/binary"
	"errors"
)

var ErrPacket = errors.New("t38: invalid or unsupported packet")

// Indicators, data types and field types are numbered as in T.38 Annex A.
const (
	NoSignal byte = iota
	CNG
	CED
	V21Preamble
	V27ter2400Training
	V27ter4800Training
	V29_7200Training
	V29_9600Training
	V17_7200Short
	V17_7200Long
	V17_9600Short
	V17_9600Long
	V17_12000Short
	V17_12000Long
	V17_14400Short
	V17_14400Long
)

const (
	V21 byte = iota
	V27ter2400
	V27ter4800
	V29_7200
	V29_9600
	V17_7200
	V17_9600
	V17_12000
	V17_14400
)

const (
	HDLCData byte = iota
	HDLCEnd
	FCSOK
	FCSBad
	FCSOKEnd
	FCSBadEnd
	NonECMData
	NonECMEnd
)

// Field is one IFP data field. Data is in T.38 transmission order.
type Field struct {
	Type byte
	Data []byte
}

// Packet holds an indicator (Count == 0) or data fields for one modem.
// Field data borrows storage from the input to Parse.
type Packet struct {
	Indicator, Modem byte
	Fields           [16]Field
	Count            int
}

// AppendIndicator appends a basic Group 3 indicator.
func AppendIndicator(dst []byte, indicator byte) []byte {
	return append(dst, indicator<<1)
}

// AppendData appends one IFP data message. Version 0 uses the original
// four-bit field header. Versions 1 and later include an extension bit.
func AppendData(dst []byte, version int, modem, kind byte, data []byte) []byte {
	h := kind << 3
	if version == 0 {
		h <<= 1
	}
	dst = append(dst, 0xc0|modem<<1, 1)
	if len(data) == 0 {
		return append(dst, h)
	}
	dst = binary.BigEndian.AppendUint16(append(dst, h|0x80), uint16(len(data)-1))
	return append(dst, data...)
}

// Parse decodes an IFP message, without a UDPTL header. Use the negotiated
// version for the entire call. The returned fields borrow b.
func Parse(b []byte, version int) (Packet, error) {
	var p Packet
	if len(b) == 1 && b[0]&0xe1 == 0 {
		p.Indicator = b[0] >> 1
		return p, nil
	}
	if len(b) < 3 || b[0]&0xe1 != 0xc0 || b[0]>>1&15 > V17_14400 || b[1] == 0 || int(b[1]) > len(p.Fields) {
		return p, ErrPacket
	}
	p.Modem, p.Count = b[0]>>1&15, int(b[1])
	b = b[2:]
	half := false
	for i := range p.Count {
		if len(b) == 0 {
			return Packet{}, ErrPacket
		}
		h := b[0]
		if version == 0 {
			if half {
				h <<= 4
			}
			half = !half && h&0x80 == 0
			p.Fields[i].Type = h >> 4 & 7
		} else {
			if h&0x40 != 0 {
				return Packet{}, ErrPacket
			}
			p.Fields[i].Type = h >> 3 & 7
		}
		if !half {
			b = b[1:]
		}
		if h&0x80 != 0 {
			if len(b) < 2 {
				return Packet{}, ErrPacket
			}
			n := int(binary.BigEndian.Uint16(b)) + 1
			if n > len(b)-2 {
				return Packet{}, ErrPacket
			}
			p.Fields[i].Data = b[2 : 2+n]
			b = b[2+n:]
		}
	}
	if half {
		b = b[1:]
	}
	if len(b) != 0 {
		return Packet{}, ErrPacket
	}
	return p, nil
}
