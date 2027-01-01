package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/simulation"
)

func TestBoardLine(t *testing.T) {
	const ms = time.Millisecond
	for _, tc := range []struct {
		cap, want           int
		fixedDial, fixedBBS bool
		outage, loss        time.Duration
		disconnected        bool
	}{
		{14400, 14400, false, false, 0, 250 * ms, false},
		{12000, 12000, false, false, 0, 250 * ms, false},
		{9600, 9600, false, false, 0, 250 * ms, false},
		{7200, 7200, false, false, 0, 250 * ms, false},
		{4800, 4800, false, false, 0, 250 * ms, false},
		{1200, 1200, false, false, 0, 250 * ms, false},
		{9600, 2400, true, false, 0, 250 * ms, false},
		{2400, 2400, false, false, 200 * ms, 250 * ms, false},
		{2400, 2400, true, false, 200 * ms, 250 * ms, false},
		{2400, 2400, true, true, 200 * ms, 250 * ms, false},
		{2400, 2400, true, true, 200 * ms, 60 * ms, true},
		{2400, 2400, true, true, 500 * ms, 250 * ms, true},
	} {
		name := fmt.Sprintf("cap%d/fixed-%t-%t/gap-%v/loss-%v", tc.cap, tc.fixedDial, tc.fixedBBS, tc.outage, tc.loss)
		t.Run(name, func(t *testing.T) {
			modem := func(role bt.Role, rate int, fixed bool) bt.Modem {
				cfg, err := modemConfig(rate, fixed, tc.loss)
				if err != nil {
					t.Fatal(err)
				}
				cfg.Role = role
				cfg.Training.WaitCarrier = true
				m, err := bt.New(cfg)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { m.Close() })
				return m
			}
			a, b := modem(bt.Originate, 14400, tc.fixedDial), modem(bt.Answer, tc.cap, tc.fixedBBS)
			cfg := simulation.Config{Codec: simulation.PCMA, Delay: 100 * ms}
			size := 128
			if tc.outage > 0 {
				cfg.Interruptions = []simulation.Outage{{Start: 10 * time.Second, Duration: tc.outage}}
				size = 4096
			}
			line, err := simulation.NewLine(cfg)
			if err != nil {
				t.Fatal(err)
			}
			rng := rand.New(rand.NewSource(42))
			up, down := make([]byte, size), make([]byte, size)
			rng.Read(up)
			rng.Read(down)
			r, err := simulation.Run(context.Background(), simulation.Call{
				Originator: a, Answerer: b, Line: line, Payload: up, Reply: down, Timeout: time.Minute,
			})
			if tc.disconnected {
				if !errors.Is(err, bt.ErrDisconnected) || len(r.ReceivedByOriginator) == 0 {
					t.Fatalf("expected a mid-call disconnect, got %v at %v", err, r.Duration)
				}
				return
			}
			if err != nil || !bytes.Equal(r.ReceivedByOriginator, down) || !bytes.Equal(r.ReceivedByAnswerer, up) {
				t.Fatalf("exchange failed at %v: %v", r.Duration, err)
			}
			for _, m := range []bt.Modem{a, b} {
				s := m.Stats()
				if s.TxBitRate != tc.want || s.RxBitRate != tc.want || s.V8 != (!tc.fixedDial && !tc.fixedBBS) {
					t.Fatalf("got %d/%d bit/s, V.8: %t", s.TxBitRate, s.RxBitRate, s.V8)
				}
			}
		})
	}
}
