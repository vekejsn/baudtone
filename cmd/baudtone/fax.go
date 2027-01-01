package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"baudtone/fax"
)

func runFax(args []string) error {
	if len(args) == 0 || args[0] != "send" && args[0] != "receive" {
		return usage
	}
	send := args[0] == "send"
	fs := flag.NewFlagSet("fax "+args[0], flag.ContinueOnError)
	addr := "127.0.0.1:5060"
	if send {
		addr = "127.0.0.1:0"
	}
	sip := addSIPFlags(fs, addr, true)
	relay := fs.Bool("t38", false, "use direct T.38 over UDPTL instead of G.711")
	timeout := fs.Duration("timeout", 15*time.Minute, "maximum time including setup")
	var cfg fax.Config
	fs.IntVar(&cfg.MaxBitRate, "max-rate", 0, "rate cap: 2400, 4800, 9600, 14400 or 7200/12000 (sender only)")
	fs.BoolVar(&cfg.DisableV17, "no-v17", false, "use only V.29 and V.27ter")
	fs.BoolVar(&cfg.DisableECM, "no-ecm", false, "disable error correction")
	fs.BoolVar(&cfg.OneDimensional, "mh", false, "use only T.4 Modified Huffman coding")
	var uri, path string
	if send {
		fs.StringVar(&uri, "to", "", "destination SIP URI")
	} else {
		fs.StringVar(&path, "output", "", "new TIFF path or existing directory")
	}
	if err := fs.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return nil
		}
		return err
	}
	if *timeout <= 0 || !sip.g711Only() {
		return usage
	}
	if send {
		if uri == "" || fs.NArg() != 1 {
			return usage
		}
		path = fs.Arg(0)
	} else {
		if path == "" || fs.NArg() != 0 {
			return usage
		}
		if fi, err := os.Stat(path); err == nil && fi.IsDir() {
			path = filepath.Join(path, time.Now().UTC().Format("fax-20060102-150405.000000000.tiff"))
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	phone, err := sip.open(ctx)
	if err != nil {
		return err
	}
	defer phone.Close()
	switch {
	case send && *relay:
		err = cfg.SendT38(ctx, phone, uri, path)
	case *relay:
		err = cfg.ReceiveT38(ctx, phone, path)
	case send:
		err = cfg.Send(ctx, phone, uri, path)
	default:
		err = cfg.Receive(ctx, phone, path)
	}
	if err == nil {
		fmt.Printf("fax %s complete: %s\n", args[0], path)
	}
	return err
}
