package sip_test

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"baudtone/fax"
)

func TestFaxCall(t *testing.T) {
	if testing.Short() {
		t.Skip("real-time fax call")
	}
	for _, name := range []string{"G711", "T38"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			faxCall(t, name == "T38")
		})
	}
}

func faxCall(t *testing.T, relay bool) {
	dir := t.TempDir()
	src, dst := filepath.Join(dir, "source.tif"), filepath.Join(dir, "received.tif")
	p := fax.Page{Fine: true, Pixels: make([]byte, fax.Stride*24)}
	for y := range p.Height() {
		p.Pixels[y*fax.Stride+10+y] = 0xff
	}
	if err := fax.WriteTIFF(src, []fax.Page{p}); err != nil {
		t.Fatal(err)
	}
	server, port := endpoint(t)
	client, _ := endpoint(t)
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		if relay {
			result <- fax.ReceiveT38(ctx, server, dst)
		} else {
			result <- fax.Receive(ctx, server, dst)
		}
	}()
	uri := fmt.Sprintf("sip:fax@127.0.0.1:%d", port)
	var err error
	if relay {
		err = fax.SendT38(ctx, client, uri, src)
	} else {
		err = fax.Send(ctx, client, uri, src)
	}
	if err != nil {
		cancel()
		t.Fatalf("sender: %v, receiver: %v", err, <-result)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	got, err := fax.ReadTIFF(dst)
	if err != nil || len(got) != 1 || !bytes.Equal(got[0].Pixels, p.Pixels) {
		t.Fatalf("fax mismatch: %d pages, %v", len(got), err)
	}
}
