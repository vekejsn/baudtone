package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	"baudtone/dtmf"
	"baudtone/wav"
)

func runDTMF(args []string) error {
	if len(args) == 0 {
		return usage
	}
	var pcm [2048]int16
	if args[0] == "detect" && len(args) == 2 {
		f, err := os.Open(args[1])
		if err != nil {
			return err
		}
		defer f.Close()
		r, err := wav.NewReader(f)
		if err != nil {
			return err
		}
		d, err := dtmf.NewDetector(r.SampleRate)
		if err != nil {
			return err
		}
		var keys []byte
		for {
			n, err := r.ReadPCM(pcm[:])
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			keys = d.Detect(keys, pcm[:n])
		}
		// Complete a final digit even when the file ends mid-tone.
		clear(pcm[:])
		for n := r.SampleRate / 40; n > 0; n -= len(pcm) {
			keys = d.Detect(keys, pcm[:min(n, len(pcm))])
		}
		_, err = fmt.Println(string(keys))
		return err
	}
	if args[0] != "generate" {
		return usage
	}
	fs := flag.NewFlagSet("dtmf generate", flag.ContinueOnError)
	var cfg dtmf.Config
	fs.IntVar(&cfg.SampleRate, "rate", 8000, "sample rate in Hz")
	fs.DurationVar(&cfg.Tone, "tone", 100*time.Millisecond, "duration per key")
	fs.DurationVar(&cfg.Gap, "gap", 70*time.Millisecond, "silence after each key")
	fs.Float64Var(&cfg.LevelDBm0, "level", -10, "level of each tone in dBm0")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 2 || fs.Arg(0) == "" || cfg.SampleRate == 0 {
		return usage
	}
	g, err := dtmf.NewGenerator(cfg)
	if err != nil {
		return err
	}
	if err = g.Queue(fs.Arg(0)); err != nil {
		return err
	}
	f, err := os.OpenFile(fs.Arg(1), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer f.Close()
	w, err := wav.NewWriter(f, cfg.SampleRate)
	if err != nil {
		return err
	}
	for {
		n := g.Generate(pcm[:])
		if n == 0 {
			return w.Close()
		}
		if err = w.WritePCM(pcm[:n]); err != nil {
			return err
		}
	}
}
