package sip_test

import (
	"context"
	"os"
	"slices"
	"testing"
	"time"

	"baudtone/codec/g711"
	"baudtone/sip"
)

// Run against SIPp's built-in UAS with -rtp_echo.
func TestSIPpEcho(t *testing.T) {
	uri := os.Getenv("BAUDTONE_SIPP_URI")
	if uri == "" {
		t.Skip("set BAUDTONE_SIPP_URI to an RTP echo server")
	}
	phone, err := sip.New(sip.Config{BindHost: os.Getenv("BAUDTONE_SIPP_BIND"), Codecs: []string{"PCMU"}, JitterBuffer: 40 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer phone.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	a, err := phone.DialAudio(ctx, uri)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	var tx, rx, want [160]int16
	for j := range 10 {
		for i := range tx {
			tx[i] = int16((j*160 + i) * 437)
			want[i] = g711.DecodeMu(g711.EncodeMu(tx[i]))
		}
		if err := a.WritePCM(ctx, tx[:]); err != nil {
			t.Fatal(err)
		}
		if err := a.ReadPCM(ctx, rx[:]); err != nil || !slices.Equal(rx[:], want[:]) {
			t.Fatalf("packet %d: %v, stats %+v", j, err, a.(sip.AudioCall).RTPStats())
		}
	}
	if err := a.Close(); err != nil {
		t.Fatal(err)
	}
}
