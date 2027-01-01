// Command bbs runs a multi-line bulletin board or dials it from a terminal.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"sync"
	"sync/atomic"
	"time"

	bt "baudtone"
	"baudtone/sip"
	"baudtone/stream"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

// V.8 selects a family. The data modem then negotiates a rate up to the
// selected profile's ceiling. Keep V.22bis available for legacy callers.
func modemConfig(rate int, fixed bool, loss time.Duration) (bt.Config, error) {
	cfg := bt.Config{Standard: bt.Auto, Link: bt.V42bis, Carrier: bt.CarrierConfig{Loss: loss}}
	if loss <= 0 || loss > time.Hour {
		return bt.Config{}, errors.New("-carrier-loss must be positive and at most 1h")
	}
	profiles := map[int][]bt.Standard{
		1200:  {bt.V22},
		2400:  {bt.V22bis},
		4800:  {bt.V32bisAt4800, bt.V22bis},
		7200:  {bt.V32bisAt7200, bt.V22bis},
		9600:  {bt.V32bisAt9600, bt.V22bis},
		12000: {bt.V32bisAt12000, bt.V22bis},
		14400: {bt.V32bis, bt.V22bis},
	}
	cfg.Standards = profiles[rate]
	if cfg.Standards == nil {
		return bt.Config{}, errors.New("-max-rate must be 1200, 2400, 4800, 7200, 9600, 12000 or 14400")
	}
	if fixed {
		if rate < 2400 {
			return bt.Config{}, errors.New("-v22bis requires -max-rate of at least 2400")
		}
		cfg.Standard, cfg.Standards = bt.V22bis, nil
	}
	return cfg, nil
}

func run(args []string) error {
	if len(args) == 0 || (args[0] != "serve" && args[0] != "dial") {
		return errors.New("usage: go run ./examples/bbs serve|dial [-h]")
	}
	server := args[0] == "serve"
	fs := flag.NewFlagSet(args[0], flag.ExitOnError)
	var bind, file, to string
	var limit int
	var idle time.Duration
	rate := fs.Int("max-rate", 14400, "maximum modem rate in bit/s (1200, 2400, 4800, 7200, 9600, 12000, 14400)")
	fixed := fs.Bool("v22bis", false, "use fixed V.22bis instead of V.8")
	jitter := fs.Duration("jitter-buffer", 100*time.Millisecond, "RTP playout delay (0 disables timed playout, maximum 200ms)")
	loss := fs.Duration("carrier-loss", 250*time.Millisecond, "time below the carrier threshold before disconnecting")
	if server {
		fs.StringVar(&bind, "bind", "127.0.0.1:15070", "local SIP IP:port")
		fs.IntVar(&limit, "max-calls", 0, "calls including training (0 = unlimited)")
		fs.DurationVar(&idle, "idle", 5*time.Minute, "time allowed per input line")
		fs.StringVar(&file, "board", "", "optional JSON file for the last 100 posts")
	} else {
		fs.StringVar(&bind, "bind", "127.0.0.1:0", "local SIP IP:port")
		fs.StringVar(&to, "to", "sip:bbs@127.0.0.1:15070", "board SIP URI")
	}
	fs.Parse(args[1:])
	if fs.NArg() != 0 || limit < 0 || (server && idle <= 0) {
		return errors.New("expected flags only, a nonnegative call limit and a positive idle timeout")
	}
	cfg, err := modemConfig(*rate, *fixed, *loss)
	if err != nil {
		return err
	}
	if *jitter < 0 || *jitter > 200*time.Millisecond {
		return errors.New("-jitter-buffer must be between 0 and 200ms")
	}
	addr, err := netip.ParseAddrPort(bind)
	if err != nil || (server && addr.Port() == 0) {
		return fmt.Errorf("invalid SIP bind address %q", bind)
	}
	phone, err := sip.New(sip.Config{BindHost: addr.Addr().String(), BindPort: int(addr.Port()), JitterBuffer: *jitter})
	if err != nil {
		return err
	}
	defer phone.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if server {
		b, err := openBoard(file)
		if err != nil {
			return err
		}
		log.Printf("BaudTone BBS listening on sip:bbs@%s", addr)
		return b.serve(ctx, phone, cfg, limit, idle)
	}
	log.Printf("Dialing %s ...", to)
	setup, cancel := context.WithTimeout(ctx, 30*time.Second)
	call, err := phone.Dial(setup, to, cfg)
	cancel()
	if err != nil {
		return err
	}
	defer call.Close()
	defer context.AfterFunc(ctx, func() { call.Close() })()
	return terminal(call)
}

func (b *board) serve(ctx context.Context, phone *sip.Phone, cfg bt.Config, limit int, idle time.Duration) error {
	ctx, stop := context.WithCancel(ctx)
	var calls sync.WaitGroup
	defer calls.Wait()
	defer stop() // Interrupt training and blocked reads before waiting for workers.
	var active atomic.Int64
	for {
		ring, err := phone.WaitRing(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		// Only this loop admits calls. Count a line before training begins.
		if limit > 0 && active.Load() >= int64(limit) {
			if err := ring.Reject(); err != nil {
				log.Printf("reject: %v", err)
			}
			continue
		}
		active.Add(1)
		calls.Add(1)
		go func() {
			defer calls.Done()
			defer active.Add(-1)
			setup, cancel := context.WithTimeout(ctx, 30*time.Second)
			call, err := ring.Answer(setup, cfg)
			cancel()
			if err != nil {
				log.Printf("answer: %v", err)
				return
			}
			defer call.Close()
			defer context.AfterFunc(ctx, func() { call.Close() })()
			log.Printf("connected %q: %s", ring.Caller(), lineInfo(call))
			if err := b.session(ctx, call, idle); err != nil && !hangup(err) {
				log.Printf("session: %v", err)
			}
		}()
	}
}

func hangup(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) || errors.Is(err, net.ErrClosed)
}

// The terminal owns stdin for the lifetime of this command. Read the call
// independently so a remote hangup can exit even while the user is typing.
func terminal(call *stream.Conn) error {
	go func() {
		in := bufio.NewScanner(os.Stdin)
		for in.Scan() {
			if _, err := io.WriteString(call, in.Text()+"\r\n"); err != nil {
				return
			}
		}
		if err := in.Err(); err != nil {
			log.Printf("stdin: %v", err)
		}
		io.WriteString(call, "quit\r\n")
	}()
	var buf [1024]byte
	for {
		n, err := call.Read(buf[:])
		// Never pass terminal escape sequences from the remote peer to stdout.
		for i, c := range buf[:n] {
			if c != '\r' && c != '\n' && (c < ' ' || c > '~') {
				buf[i] = '?'
			}
		}
		if _, writeErr := os.Stdout.Write(buf[:n]); writeErr != nil {
			return writeErr
		}
		if err != nil {
			if hangup(err) {
				return nil
			}
			return err
		}
	}
}
