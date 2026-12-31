package t38

import (
	"bytes"
	"testing"
)

func TestUDPTL(t *testing.T) {
	// A loss burst across the 16-bit sequence boundary, followed by
	// a delayed duplicate and a loss longer than the redundancy history.
	e := Encoder{seq: 65534}
	var d Decoder
	var got []byte
	put := func(p []byte, gap int) {
		if gap != 0 {
			got = append(got, 0xff, byte(gap))
		}
		got = append(got, p...)
	}
	var late []byte
	for i := byte(0); i <= 7; i++ {
		b, err := e.Encode([]byte{i})
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			late = bytes.Clone(b)
		}
		if i == 0 || i == 3 || i == 7 {
			if err = d.Decode(b, put); err != nil {
				t.Fatal(err)
			}
		}
		if i == 3 {
			if !bytes.Equal(b, []byte{0, 1, 1, 3, 0, 2, 1, 2, 1, 1}) {
				t.Fatalf("wire %x", b)
			}
			if err = d.Decode(late, put); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !bytes.Equal(got, []byte{0, 1, 2, 3, 0xff, 1, 5, 6, 7}) || d.Lost != 1 || d.Recovered != 4 || d.Duplicates != 1 {
		t.Fatalf("%x %+v", got, d)
	}
}

func TestMalformedRedundancy(t *testing.T) {
	var e Encoder
	var d Decoder
	payload := bytes.Repeat([]byte{0x55}, 260)
	e.Encode(payload)
	p, err := e.Encode(payload)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	put := func(b []byte, gap int) {
		n++
		if gap != 0 || !bytes.Equal(payload, b) {
			t.Fatalf("gap %d data %x", gap, b)
		}
	}
	for i := range p {
		if err = d.Decode(p[:i], put); err == nil || n != 0 {
			t.Fatalf("accepted truncation at %d", i)
		}
	}
	if err = d.Decode(p, put); err != nil || n != 2 {
		t.Fatalf("full datagram n=%d err=%v", n, err)
	}
}

func TestFields(t *testing.T) {
	for version, b := range [][]byte{
		{0xc0, 3, 0x80, 0, 2, 0xff, 0xc8, 0x01, 0x21},
		{0xc0, 3, 0x80, 0, 2, 0xff, 0xc8, 0x01, 0x10, 0x08},
	} {
		for i := range b {
			if _, err := Parse(b[:i], version); err == nil {
				t.Fatalf("parsed partial packet %x", b[:i])
			}
		}
		p, err := Parse(b, version)
		if err != nil || p.Count != 3 || !bytes.Equal(p.Fields[0].Data, b[5:8]) || p.Fields[1].Type != FCSOK || p.Fields[2].Type != HDLCEnd {
			t.Fatalf("v%d %+v %v", version, p, err)
		}
	}
}
