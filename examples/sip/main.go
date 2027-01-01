// Command sip exchanges two fixed-size messages over local modem calls.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"sync"
	"time"

	bt "baudtone"
	"baudtone/sip"
	"baudtone/stream"
)

func main() {
	const usage = "usage: go run ./examples/sip answer|dial|listen [-v8] [-max-calls N]"
	if len(os.Args) < 2 {
		log.Fatal(usage)
	}
	mode := os.Args[1]
	var maxCalls int
	fs := flag.NewFlagSet(mode, flag.ExitOnError)
	v8 := fs.Bool("v8", false, "negotiate the modem family instead of forcing V.22bis")
	switch mode {
	case "listen":
		fs.IntVar(&maxCalls, "max-calls", 0, "maximum simultaneous calls, including training (0 = unlimited)")
	case "answer", "dial":
	default:
		log.Fatal(usage)
	}
	fs.Parse(os.Args[2:])
	if maxCalls < 0 || fs.NArg() != 0 {
		log.Fatal(usage)
	}
	cfg := bt.Config{Standard: bt.V22bis, Link: bt.V42bis}
	if *v8 {
		cfg.Standard = bt.Auto
	}
	if err := run(mode, maxCalls, cfg); err != nil {
		log.Fatal(err)
	}
}

func run(mode string, maxCalls int, cfg bt.Config) error {
	answer := mode != "dial"
	local := sip.Config{BindHost: "127.0.0.1"}
	if answer {
		local.BindPort = 15060
	}
	phone, err := sip.New(local)
	if err != nil {
		return err
	}
	defer phone.Close()

	if mode == "listen" {
		return listen(phone, cfg, maxCalls)
	}
	if answer {
		fmt.Println("Waiting on 127.0.0.1:15060")
	}

	setup, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var call *stream.Conn
	if answer {
		call, err = phone.Accept(setup, cfg)
	} else {
		call, err = phone.Dial(setup, "sip:modem@127.0.0.1:15060", cfg)
	}
	if err != nil {
		return err
	}
	return exchange(call, answer)
}

func listen(phone *sip.Phone, cfg bt.Config, maxCalls int) error {
	var calls sync.WaitGroup
	defer calls.Wait() // Keep the phone open while existing calls finish.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	slots := make(chan struct{}, maxCalls)
	fmt.Println("Waiting on 127.0.0.1:15060")
	for {
		ring, err := phone.WaitRing(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if maxCalls > 0 {
			select {
			case slots <- struct{}{}:
			default:
				if err := ring.Reject(); err != nil {
					log.Printf("reject: %v", err)
				}
				continue
			}
		}
		// Answer waits for carrier, so even training belongs in the worker.
		calls.Add(1)
		go func() {
			defer calls.Done()
			if maxCalls > 0 {
				defer func() { <-slots }()
			}
			fmt.Printf("Incoming call from %q\n", ring.Caller())
			setup, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			call, err := ring.Answer(setup, cfg)
			cancel()
			if err != nil {
				log.Printf("answer: %v", err)
				return
			}
			if err := exchange(call, true); err != nil {
				log.Printf("exchange: %v", err)
			}
		}()
	}
}

func exchange(call *stream.Conn, answer bool) error {
	defer call.Close()
	if s := call.Stats(); s.V8 {
		fmt.Printf("V.8 selected %s at %d bps\n", s.Standard, s.RxBitRate)
	}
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
