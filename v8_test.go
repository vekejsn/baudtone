package baudtone_test

import (
	"bytes"
	"context"
	"errors"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/simulation"
)

func TestV8Data(t *testing.T) {
	for _, tc := range []struct {
		name           string
		caller, answer []bt.Standard
		link           bt.LinkMode
		tx, rx         int
	}{
		{"default", nil, nil, bt.V42bis, 14400, 14400},
		{"rate cap", []bt.Standard{bt.V22bis, bt.V32bisAt9600}, nil, bt.NoLink, 9600, 9600},
		{"V22bis", nil, []bt.Standard{bt.V21, bt.V22bis}, bt.NoLink, 2400, 2400},
		{"V22", []bt.Standard{bt.V22}, nil, bt.V42, 1200, 1200},
		{"V23", nil, []bt.Standard{bt.V23}, bt.NoLink, 75, 1200},
		{"V21", []bt.Standard{bt.V21}, nil, bt.NoLink, 300, 300},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newModem(t, bt.Config{Standard: bt.Auto, Standards: tc.caller, Link: tc.link})
			b := newModem(t, bt.Config{Standard: bt.Auto, Standards: tc.answer, Link: tc.link, Role: bt.Answer})
			imp := simulation.Config{Codec: simulation.PCMA, Delay: 37 * time.Millisecond, SNR: 32}
			if tc.tx == 9600 {
				imp.EchoGain, imp.EchoDelay = .35, 20*time.Millisecond
			}
			line, err := simulation.NewLine(imp)
			if err != nil {
				t.Fatal(err)
			}
			call := simulation.Call{Originator: a, Answerer: b, Line: line, Payload: []byte("hello"), Reply: []byte("answer"), Timeout: 12 * time.Second}
			result, err := simulation.Run(context.Background(), call)
			if err != nil || !bytes.Equal(result.ReceivedByOriginator, call.Reply) || !bytes.Equal(result.ReceivedByAnswerer, call.Payload) {
				t.Fatalf("exchange: %+v, %v; profiles %v/%v", result, err, a.Stats().Standard, b.Stats().Standard)
			}
			x, y := a.Stats(), b.Stats()
			if !x.V8 || !y.V8 || x.TxBitRate != tc.tx || x.RxBitRate != tc.rx || y.TxBitRate != tc.rx || y.RxBitRate != tc.tx {
				t.Fatalf("unexpected negotiation: %+v, %+v", x, y)
			}
		})
	}
}

func TestV8ResetAndLegacy(t *testing.T) {
	for _, role := range []bt.Role{bt.Originate, bt.Answer} {
		auto := newModem(t, bt.Config{Standard: bt.Auto, Role: role})
		for _, s := range []bt.Standard{bt.V32bis, bt.V22bis, bt.V21, bt.V23} {
			if err := auto.Reset(); err != nil || auto.Stats().Standard != bt.Auto {
				t.Fatalf("reset: %v, %v", err, auto.Stats().Standard)
			}
			peer := newModem(t, bt.Config{Standard: s, Role: role ^ 1, Training: bt.TrainingConfig{WaitCarrier: true}})
			if _, err := auto.Write([]byte("queued")); err != nil {
				t.Fatal(err)
			}
			var x, y [80]int16
			for range 1000 {
				passPCM(t, auto, peer, x[:])
				passPCM(t, peer, auto, y[:])
				if peer.Stats().RxBytes >= 6 {
					break
				}
			}
			if stats := auto.Stats(); stats.V8 || stats.Standard != s || peer.Stats().RxBytes != 6 {
				t.Fatalf("role %d, peer %v: got %v, V.8 %v, %d bytes", role, s, stats.Standard, stats.V8, peer.Stats().RxBytes)
			}
			check(t, peer, []byte("queued"))
		}
	}
}

func TestV8Failure(t *testing.T) {
	for _, c := range []bt.Config{
		{Standard: bt.Auto, Standards: []bt.Standard{}},
		{Standard: bt.Auto, Standards: []bt.Standard{bt.Bell212A}},
		{Standard: bt.Auto, Standards: []bt.Standard{bt.V21}, Link: bt.V42},
		{Standard: bt.Auto, SampleRate: 16000},
		{Standard: bt.V21, Standards: []bt.Standard{bt.V22}},
	} {
		if _, err := bt.New(c); !errors.Is(err, bt.ErrConfig) {
			t.Errorf("accepted %+v", c)
		}
	}
	a := newModem(t, bt.Config{Standard: bt.Auto, Standards: []bt.Standard{bt.V22bis}})
	b := newModem(t, bt.Config{Standard: bt.Auto, Role: bt.Answer, Standards: []bt.Standard{bt.V32bis}})
	line, _ := simulation.NewLine(simulation.Config{})
	_, err := simulation.Run(context.Background(), simulation.Call{Originator: a, Answerer: b, Line: line})
	if !errors.Is(err, bt.ErrMode) || b.State() != bt.Disconnected {
		t.Fatalf("incompatible menus: %v, %v", err, b.State())
	}
	silent := newModem(t, bt.Config{Standard: bt.Auto, Training: bt.TrainingConfig{Timeout: time.Second}})
	if err := silent.Receive(make([]int16, 8000)); !errors.Is(err, bt.ErrTimeout) {
		t.Fatalf("silent line: %v", err)
	}
}

func TestV8RequiredLink(t *testing.T) {
	for _, role := range []bt.Role{bt.Originate, bt.Answer} {
		cfg := bt.Config{Standard: bt.Auto, Role: role, Link: bt.V42bis}
		m := newModem(t, cfg)
		if err := m.SendBreak(time.Second); !errors.Is(err, bt.ErrMode) {
			t.Fatalf("BREAK before negotiation: %v", err)
		}
		peer := newModem(t, bt.Config{Standard: bt.Auto, Role: role ^ 1})
		a, b := m, peer
		if role == bt.Answer {
			a, b = b, a
		}
		line, _ := simulation.NewLine(simulation.Config{})
		_, err := simulation.Run(context.Background(), simulation.Call{Originator: a, Answerer: b, Line: line})
		if !errors.Is(err, bt.ErrMode) || m.State() != bt.Disconnected {
			t.Fatalf("role %d accepted unprotected call: %v, %v", role, err, m.State())
		}
	}
}
