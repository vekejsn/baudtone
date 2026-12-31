// Command baudtone generates and decodes modem recordings and tests lines.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"math/bits"
	"math/rand"
	"os"
	"time"

	bt "baudtone"
	"baudtone/simulation"
	"baudtone/wav"
)

var standards = []bt.Standard{bt.V21, bt.V23, bt.Bell103, bt.V22, bt.Bell212A, bt.V22bis}

func parseStandard(name string) bt.Standard {
	for _, s := range standards {
		if name == s.String() {
			return s
		}
	}
	return 0
}

func standardFlag(fs *flag.FlagSet, defaultStandard bt.Standard) *string {
	return fs.String("standard", defaultStandard.String(), "v21, v23, bell103, v22, bell212a, v22bis")
}

func linkFlag(fs *flag.FlagSet, cfg *bt.Config) {
	fs.Func("link", "off (default), v42 (LAPM), or v42bis (LAPM with compression)", func(s string) error {
		switch s {
		case "off":
			cfg.Link = bt.NoLink
		case "v42":
			cfg.Link = bt.V42
		case "v42bis":
			cfg.Link = bt.V42bis
		default:
			return bt.ErrConfig
		}
		return nil
	})
}

var usage = errors.New("usage: baudtone standards | encode [flags] in.bin out.wav | decode [flags] in.wav [out.bin] | analyze in.wav | loopback [flags] | benchmark [flags] | hayes [--pty] [flags] | dtmf generate [flags] digits out.wav | dtmf detect in.wav | fax send --to URI [flags] in.tiff | fax receive --output out.tiff [flags]")

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return usage
	}
	cmd := args[0]
	switch cmd {
	case "fax":
		return runFax(args[1:])
	case "dtmf":
		return runDTMF(args[1:])
	case "hayes":
		return runHayes(args[1:])
	case "standards":
		for _, s := range standards {
			tx, rx, _ := bt.Config{Standard: s}.Channels()
			modulation := "FSK"
			if tx.Carrier != 0 {
				modulation = "DPSK"
			}
			if s == bt.V22bis {
				modulation = "16-QAM"
			}
			fmt.Printf("%-8s %-6s originate %4d bps  answer %4d bps\n", s, modulation, tx.BitRate, rx.BitRate)
		}
		return nil
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	standard := standardFlag(fs, bt.V21)
	peer := fs.String("peer", "", "answering modem standard for loopback or benchmark (default: same as caller)")
	role := fs.String("role", "originate", "role of the transmitter on the recording: originate or answer")
	cfg := bt.Config{}
	if cmd == "loopback" || cmd == "benchmark" {
		linkFlag(fs, &cfg)
	}
	fs.BoolVar(&cfg.ReverseChannels, "reverse", false, "reverse V.23 channels")
	fs.IntVar(&cfg.SampleRate, "rate", 8000, "sample rate (decode uses WAV header)")
	size := fs.Int("bytes", 256, "bytes per direction")
	imp := simulation.Config{}
	fs.Float64Var(&imp.SNR, "snr", 0, "line SNR (dB, 0 disables noise)")
	fs.Float64Var(&imp.ClockDriftPPM, "drift", 0, "clock drift in ppm")
	fs.Float64Var(&imp.FrequencyShift, "shift", 0, "frequency shift in Hz")
	fs.DurationVar(&imp.Delay, "delay", 0, "line delay")
	fs.Int64Var(&imp.Seed, "seed", 1, "random seed")
	codec := fs.String("codec", "linear", "linear, pcma, pcmu")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}
	cfg.Standard = parseStandard(*standard)
	if *role == "answer" {
		cfg.Role = bt.Answer
	} else if *role != "originate" {
		return bt.ErrConfig
	}
	if _, _, err := cfg.Channels(); err != nil {
		return err
	}
	switch cmd {
	case "encode":
		if fs.NArg() != 2 {
			return usage
		}
		return encode(cfg, fs.Arg(0), fs.Arg(1))
	case "decode":
		if fs.NArg() < 1 || fs.NArg() > 2 {
			return usage
		}
		cfg.Role ^= 1
		out := os.Stdout
		if fs.NArg() == 2 {
			f, err := os.OpenFile(fs.Arg(1), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
			if err != nil {
				return err
			}
			defer f.Close()
			out = f
		}
		_, err := decode(cfg, fs.Arg(0), out)
		return err
	case "analyze":
		if fs.NArg() != 1 {
			return usage
		}
		for _, s := range standards {
			for _, r := range []bt.Role{bt.Originate, bt.Answer} {
				stats, err := decode(bt.Config{Standard: s, Role: r}, fs.Arg(0), io.Discard)
				if err != nil && !errors.Is(err, bt.ErrDisconnected) {
					return err
				}
				fmt.Printf("%-8s sender=%-9s bytes=%d framing_errors=%d\n", s, []string{"answer", "originate"}[r], stats.RxBytes, stats.FramingErrors)
			}
		}
		return nil
	case "loopback", "benchmark":
		switch *codec {
		case "linear":
		case "pcma":
			imp.Codec = simulation.PCMA
		case "pcmu":
			imp.Codec = simulation.PCMU
		default:
			return bt.ErrConfig
		}
		imp.SampleRate = cfg.SampleRate
		answer := cfg.Standard
		if *peer != "" {
			answer = parseStandard(*peer)
			if answer == 0 {
				return bt.ErrConfig
			}
		}
		return loop(cfg, answer, imp, *size)
	}
	return usage
}

func encode(cfg bt.Config, input, output string) error {
	cfg.Training.BypassHandshake = true
	m, err := bt.New(cfg)
	if err != nil {
		return err
	}
	defer m.Close()
	src, err := os.Open(input)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(output, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer dst.Close()
	w, err := wav.NewWriter(dst, m.Config().SampleRate)
	if err != nil {
		return err
	}
	pcm := make([]int16, m.Config().SampleRate/50)
	data := make([]byte, 4096)
	var queued uint64
	send := func() error {
		if err := m.Transmit(pcm); err != nil {
			return err
		}
		return w.WritePCM(pcm)
	}
	for {
		n, err := src.Read(data)
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if _, err = m.Write(data[:n]); err != nil {
			return err
		}
		queued += uint64(n)
		for m.Stats().TxBytes < queued {
			if err := send(); err != nil {
				return err
			}
		}
	}
	// Complete the last frame (up to 134 ms on the V.23 back channel).
	for range 12 {
		if err := send(); err != nil {
			return err
		}
	}
	return w.Close()
}

func decode(cfg bt.Config, path string, out io.Writer) (bt.Stats, error) {
	cfg.Training.BypassHandshake = true
	f, err := os.Open(path)
	if err != nil {
		return bt.Stats{}, err
	}
	defer f.Close()
	r, err := wav.NewReader(f)
	if err != nil {
		return bt.Stats{}, err
	}
	cfg.SampleRate = r.SampleRate
	m, err := bt.New(cfg)
	if err != nil {
		return bt.Stats{}, err
	}
	defer m.Close()
	p := make([]int16, 4096)
	buf := make([]byte, 1024)
	for {
		n, err := r.ReadPCM(p)
		if err == io.EOF {
			break
		}
		if err != nil {
			return m.Stats(), err
		}
		err = m.Receive(p[:n])
		size, _ := m.ReadAvailable(buf)
		if _, e := out.Write(buf[:size]); e != nil {
			return m.Stats(), e
		}
		if err == bt.ErrDisconnected {
			break
		}
		if err != nil {
			return m.Stats(), err
		}
	}
	if m.Stats().RxBits == 0 {
		return m.Stats(), bt.ErrDisconnected
	}
	return m.Stats(), nil
}

func loop(cfg bt.Config, peer bt.Standard, imp simulation.Config, n int) error {
	if n < 1 || n > 1<<20 {
		return bt.ErrConfig
	}
	cfg.Role = bt.Originate
	a, err := bt.New(cfg)
	if err != nil {
		return err
	}
	defer a.Close()
	cfg.Role, cfg.Standard = bt.Answer, peer
	b, err := bt.New(cfg)
	if err != nil {
		return err
	}
	defer b.Close()
	line, err := simulation.NewLine(imp)
	if err != nil {
		return err
	}
	src := rand.New(rand.NewSource(imp.Seed))
	left, right := make([]byte, n), make([]byte, n)
	src.Read(left)
	src.Read(right)
	tx, _, _ := a.Config().Channels()
	rx, _, _ := b.Config().Channels()
	timeout := time.Duration(n*10/min(tx.BitRate, rx.BitRate)+7)*time.Second + 6*imp.Delay
	if cfg.Link != bt.NoLink {
		timeout = 2*timeout + 15*time.Second
	}
	start := time.Now()
	result, err := simulation.Run(context.Background(), simulation.Call{Originator: a, Answerer: b, Line: line, Payload: left, Reply: right, Timeout: timeout})
	if err != nil {
		return err
	}
	diff := func(buf, want []byte) int {
		k := len(buf)
		bad := max(k-n, n-k) * 8
		for i := 0; i < min(n, k); i++ {
			bad += bits.OnesCount8(buf[i] ^ want[i])
		}
		return bad
	}
	bad := diff(result.ReceivedByOriginator, right) + diff(result.ReceivedByAnswerer, left)
	fmt.Printf("%s ↔ %s (%d/%d bps): %d bits, %d errors, BER %.6g, simulated %s, elapsed %s\n", a.Config().Standard, peer, a.Stats().TxBitRate, b.Stats().TxBitRate, n*16, bad, float64(bad)/float64(n*16), result.Duration, time.Since(start))
	if cfg.Link != bt.NoLink {
		x, y := a.Stats().Link, b.Stats().Link
		fmt.Printf("LAPM: %d information octets, %d bad frames, %d retransmissions, V.42bis TX/RX: %t/%t\n", x.TxOctets+y.TxOctets, x.BadFrames+y.BadFrames, x.Retransmissions+y.Retransmissions, x.TxCompression, x.RxCompression)
	}
	if bad != 0 {
		return errors.New("loopback mismatch")
	}
	return nil
}
