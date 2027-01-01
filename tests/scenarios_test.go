//go:build scenarios

package tests

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"slices"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/simulation"
)

// TestLineScenarios compares duplex transfers, not just carrier acquisition.
// The stress cases deliberately include unusable lines. Losing a call is a
// measurement; a successful LAPM call returning the wrong bytes is a failure.
func TestLineScenarios(t *testing.T) {
	const ms = time.Millisecond
	base := simulation.Config{
		Codec: simulation.PCMA, Delay: 60 * ms, SNR: 30,
		ClockDriftPPM: 40, BandLimit: true,
	}
	run := func(name string, line simulation.Config, caller, server bt.Standard, link bt.LinkMode) {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			measureLine(t, line, bt.Config{Standard: caller, Link: link}, bt.Config{Standard: server, Link: link}, 30, 8192)
		})
	}
	v22bis := func(name string, line simulation.Config) {
		run(name, line, bt.V22bis, bt.V22bis, bt.V42bis)
	}

	for _, loss := range []float64{0, .001, .005, .01, .02} {
		line := base
		line.PacketLoss = loss
		name := fmt.Sprintf("loss-%.1f%%/", loss*100)
		v22bis(name+"v22bis", line)
		if loss <= .005 {
			run(name+"no-lapm", line, bt.V22bis, bt.V22bis, bt.NoLink)
			run(name+"lapm-only", line, bt.V22bis, bt.V22bis, bt.V42)
			run(name+"v22", line, bt.V22, bt.V22, bt.V42bis)
			run(name+"v32-4800", line, bt.V32At4800, bt.V32At4800, bt.V42bis)
			run(name+"v32", line, bt.V32, bt.V32, bt.V42bis)
			run(name+"v32bis", line, bt.V32bis, bt.V32bis, bt.V42bis)
			run(name+"v22bis-to-auto", line, bt.V22bis, bt.Auto, bt.V42bis)
			run(name+"auto-to-auto", line, bt.Auto, bt.Auto, bt.V42bis)
			t.Run(name+"auto-limited", func(t *testing.T) {
				t.Parallel()
				caller := bt.Config{Standard: bt.Auto, Link: bt.V42bis}
				server := caller
				server.Standards = []bt.Standard{bt.V22bis}
				measureLine(t, line, caller, server, 30, 8192)
			})
			t.Run(name+"long", func(t *testing.T) {
				t.Parallel()
				cfg := bt.Config{Standard: bt.V22bis, Link: bt.V42bis}
				measureLine(t, line, cfg, cfg, 10, 128<<10)
			})
		}
	}
	for _, delay := range []int{10, 120, 200, 300} {
		line := base
		line.Delay = time.Duration(delay) * ms
		v22bis("delay-"+line.Delay.String(), line)
	}
	for _, duration := range []int{20, 40, 60, 80, 120, 200} {
		line := base
		line.Interruptions = []simulation.Outage{{Start: 10 * time.Second, Duration: time.Duration(duration) * ms}}
		v22bis(fmt.Sprintf("outage-%dms", duration), line)
		if duration == 200 {
			t.Run("outage-200ms-extended", func(t *testing.T) {
				t.Parallel()
				cfg := bt.Config{Standard: bt.V22bis, Link: bt.V42bis, Carrier: bt.CarrierConfig{Loss: 250 * ms}}
				measureLine(t, line, cfg, cfg, 30, 8192)
			})
		}
	}
	for _, ppm := range []int{0, 100, 200, 500} {
		line := base
		line.ClockDriftPPM = float64(ppm)
		v22bis(fmt.Sprintf("drift-%dppm", ppm), line)
	}
	for _, snr := range []int{20, 16, 14, 12} {
		line := base
		line.SNR = float64(snr)
		v22bis(fmt.Sprintf("snr-%ddB", snr), line)
	}
	for _, gain := range []float64{.1, .35, .5} {
		line := base
		line.EchoGain, line.EchoDelay = gain, 20*ms
		v22bis(fmt.Sprintf("echo-%.0f%%", gain*100), line)
	}
	line := base
	line.Codec = simulation.PCMU
	v22bis("pcmu", line)
	line = base
	line.Delay, line.PacketLoss, line.SNR = 120*ms, .001, 24
	line.EchoGain, line.EchoDelay, line.ClockDriftPPM = .1, 20*ms, 100
	v22bis("combined", line)
}

func measureLine(t *testing.T, line simulation.Config, caller, server bt.Config, trials, size int) {
	// Budget roughly 3.5 times the clean transfer time, including on V.22.
	limit := 2 * time.Minute * time.Duration(size/8192)
	if caller.Standard == bt.V22 {
		limit *= 2
	}
	var times []time.Duration
	var retries uint64
	var mismatches, failures, partial int
	rates := make(map[int]int)
	errs := make(map[string]int)
	for seed := int64(1); seed <= int64(trials); seed++ {
		end := func(role bt.Role, cfg bt.Config) bt.Modem {
			cfg.Role = role
			cfg.Training = bt.TrainingConfig{WaitCarrier: true, Timeout: 30 * time.Second}
			m, err := bt.New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			return m
		}
		a, b := end(bt.Originate, caller), end(bt.Answer, server)
		// Adjacent seeds drive opposite directions. Use independent pairs
		// across trials, but repeat the same pairs for each line profile.
		line.Seed = 100 * seed
		l, err := simulation.NewLine(line)
		if err != nil {
			t.Fatal(err)
		}
		rng := rand.New(rand.NewSource(seed))
		up, down := make([]byte, size), make([]byte, size)
		rng.Read(up)
		rng.Read(down)
		result, err := simulation.Run(context.Background(), simulation.Call{
			Originator: a, Answerer: b, Line: l, Payload: up, Reply: down, Timeout: limit,
		})
		tx, rx := a.Stats(), b.Stats()
		a.Close()
		b.Close()
		switch {
		case err != nil:
			failures++
			errs[err.Error()]++
			// A modem timeout can also mean LAPM exhausted its retries.
			if len(result.ReceivedByOriginator)+len(result.ReceivedByAnswerer) > 0 {
				partial++
			}
			impaired := line.PacketLoss > 0 || len(line.Interruptions) > 0
			if !impaired || !(errors.Is(err, bt.ErrTimeout) || errors.Is(err, bt.ErrDisconnected) || errors.Is(err, simulation.ErrTimeout)) {
				t.Errorf("seed %d: unexpected call failure: %v", seed, err)
			}
		case !bytes.Equal(up, result.ReceivedByAnswerer) || !bytes.Equal(down, result.ReceivedByOriginator):
			mismatches++
			if caller.Link != bt.NoLink || line.PacketLoss == 0 {
				t.Errorf("seed %d: payload mismatch (%d/%d bytes received)", seed,
					len(result.ReceivedByAnswerer), len(result.ReceivedByOriginator))
			}
		default:
			times = append(times, result.Duration)
			retries += tx.Link.Retransmissions + rx.Link.Retransmissions
			rates[tx.TxBitRate]++
		}
	}
	median := "-"
	if n := len(times); n != 0 {
		slices.Sort(times)
		median = ((times[(n-1)/2] + times[n/2]) / 2).String()
	}
	t.Logf("%s exact=%d/%d mismatches=%d failed=%d failedAfterData=%d median=%s retries=%d rates=%v errors=%v",
		t.Name(), len(times), trials, mismatches, failures, partial, median, retries, rates, errs)
}
