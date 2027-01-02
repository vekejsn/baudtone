package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	bt "baudtone"
	"baudtone/hayes"
	"baudtone/hayes/sipline"
)

type stdio struct {
	io.ReadCloser
	io.Writer
}

func runHayes(args []string) error {
	fs := flag.NewFlagSet("hayes", flag.ContinueOnError)
	cfg := bt.Config{}
	fs.IntVar(&cfg.BufferSize, "buffer-size", 8192, "modem serial queue bytes per direction")
	linkFlag(fs, &cfg)
	pty := fs.Bool("pty", false, "create a raw pseudo-terminal instead of stdin/stdout")
	com := fs.String("com", "", "existing Windows serial port, e.g. COM10 (8N1, no flow control)")
	baud := fs.Int("baud", 115200, "local serial speed for --com, independent of the modem rate")
	standard := standardFlag(fs, bt.V22)
	maxRate := fs.Int("max-rate", 0, "cap --standard auto in bit/s (1200, 2400, 4800, 7200, 9600, 12000, 14400)")
	fs.DurationVar(&cfg.Carrier.Loss, "carrier-loss", 60*time.Millisecond, "time below the carrier threshold before disconnecting")
	fs.BoolVar(&cfg.ReverseChannels, "reverse", false, "reverse V.23 channels")
	fs.BoolVar(&cfg.Training.AutoRetrain, "retrain", false, "enable V.32bis retraining and rate fallback")
	sip := addSIPFlags(fs, "127.0.0.1:5060", false)
	server := fs.String("server", "", "SIP host[:port] for numeric ATD destinations")
	auto := fs.Int("auto-answer", 0, "answer after this many rings (0 for manual)")
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if fs.NArg() != 0 || *auto < 0 || *auto > 255 {
		return bt.ErrConfig
	}
	if *com != "" && *pty {
		return errors.New("choose either --com or --pty")
	}
	if *baud <= 0 || (fsHasFlag(fs, "baud") && *com == "") {
		return errors.New("--baud requires --com and a positive serial speed")
	}
	cfg.Standard = parseStandard(*standard)
	if *maxRate != 0 && cfg.SetMaxRate(*maxRate) != nil {
		return errors.New("--max-rate requires --standard auto and a supported bit rate")
	}
	probe, err := bt.New(cfg)
	if err != nil {
		return err
	}
	probe.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	phone, err := sip.open(ctx)
	if err != nil {
		return err
	}
	defer phone.Close()
	var terminal io.ReadWriteCloser
	switch {
	case *com != "":
		terminal, err = hayes.OpenCOM(*com, *baud)
		if err != nil {
			return err
		}
		fmt.Printf("Hayes modem on %s at %d baud, 8N1\n", *com, *baud)
	case *pty:
		var path string
		terminal, path, err = hayes.OpenPTY()
		if err != nil {
			return err
		}
		fmt.Println(path)
	default:
		// Inherited stdin can be a blocking descriptor: Close doesn't
		// necessarily wake a pending read. Give Run a cancellable pipe so
		// it can hang up and release SIP resources on process shutdown.
		reader, writer := io.Pipe()
		go func() {
			_, err := io.Copy(writer, os.Stdin)
			writer.CloseWithError(err)
		}()
		terminal = stdio{reader, os.Stdout}
	}
	line := sipline.Line{Phone: phone, Modem: cfg, Server: *server}
	err = hayes.Run(ctx, terminal, hayes.Config{Line: line, AutoAnswer: *auto})
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func fsHasFlag(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}
