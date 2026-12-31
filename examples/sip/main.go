// Command sip exchanges two fixed-size messages over a local V.22bis call.
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"time"

	bt "baudtone"
	"baudtone/sip"
	"baudtone/stream"
)

func main() {
	if len(os.Args) != 2 || (os.Args[1] != "answer" && os.Args[1] != "dial") {
		log.Fatal("usage: go run ./examples/sip answer|dial")
	}
	if err := run(os.Args[1] == "answer"); err != nil {
		log.Fatal(err)
	}
}

func run(answer bool) error {
	local := sip.Config{BindHost: "127.0.0.1"}
	if answer {
		local.BindPort = 15060
	}
	phone, err := sip.New(local)
	if err != nil {
		return err
	}
	defer phone.Close()

	setup, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cfg := bt.Config{Standard: bt.V22bis, Link: bt.V42bis}
	var call *stream.Conn
	if answer {
		fmt.Println("Waiting on 127.0.0.1:15060")
		call, err = phone.Accept(setup, cfg)
	} else {
		call, err = phone.Dial(setup, "sip:modem@127.0.0.1:15060", cfg)
	}
	if err != nil {
		return err
	}
	defer call.Close()
	if err := call.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}

	// The answering side sends the first four bytes. A stream read can
	// return fewer bytes than the peer wrote, even on a reliable link.
	if answer {
		if _, err := call.Write([]byte("PING")); err != nil {
			return err
		}
	}
	var msg [4]byte
	if _, err := io.ReadFull(call, msg[:]); err != nil {
		return err
	}
	want := "PING"
	if answer {
		want = "PONG"
	}
	if string(msg[:]) != want {
		return fmt.Errorf("expected %s, received %q", want, msg)
	}
	fmt.Printf("Received %s at %d bps\n", want, call.Stats().RxBitRate)
	ctx, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	if answer {
		// Keep the reverse channel open for the caller's LAPM acknowledgment.
		select {
		case <-call.Done():
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if _, err := call.Write([]byte("PONG")); err != nil {
		return err
	}
	return call.Drain(ctx)
}
