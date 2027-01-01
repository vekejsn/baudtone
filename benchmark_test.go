package baudtone_test

import (
	"bytes"
	"math/rand"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/simulation"
)

// Exclude the simulator, SIP and optional link layers. Report allocation
// volume per new caller and per reset of an existing caller separately.
func BenchmarkModemStorage(b *testing.B) {
	for _, std := range []bt.Standard{bt.V21, bt.V22bis, bt.V32bis} {
		cfg := bt.Config{Standard: std}
		b.Run(std.String()+"/new", func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				m, err := bt.New(cfg)
				if err != nil {
					b.Fatal(err)
				}
				m.Close()
			}
		})
		b.Run(std.String()+"/reset", func(b *testing.B) {
			m, err := bt.New(cfg)
			if err != nil {
				b.Fatal(err)
			}
			defer m.Close()
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				if err := m.Reset(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// Each iteration processes 20 ms of full-duplex PCM at both ends. Exclude
// training and check that the benchmark never silently measures a dead line.
func BenchmarkDuplex(b *testing.B) {
	for _, std := range []bt.Standard{bt.V21, bt.V22bis, bt.V32bis} {
		b.Run(std.String(), func(b *testing.B) {
			newEnd := func(role bt.Role) bt.Modem {
				m, err := bt.New(bt.Config{Standard: std, Role: role})
				if err != nil {
					b.Fatal(err)
				}
				b.Cleanup(func() { m.Close() })
				return m
			}
			a, z := newEnd(bt.Originate), newEnd(bt.Answer)
			var x, y [160]int16
			step := func() {
				if a.Transmit(x[:]) != nil || z.Transmit(y[:]) != nil ||
					a.Receive(y[:]) != nil || z.Receive(x[:]) != nil {
					b.Fatal("PCM exchange failed")
				}
			}
			for i := 0; !a.Carrier() || !z.Carrier(); i++ {
				if i >= 500 {
					b.Fatal("training failed")
				}
				step()
			}
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				step()
			}
		})
	}
}

// BenchmarkTransfer measures both endpoints of a busy 20 ms audio block.
// Run with -cpu=1 on the target device. The per-modem figure includes half
// the line simulation and byte checks, but excludes SIP and socket I/O.
func BenchmarkTransfer(b *testing.B) {
	for _, tc := range []struct {
		name  string
		std   bt.Standard
		codec simulation.Codec
		echo  float64
		link  bt.LinkMode
	}{
		{"v22bis-pcma", bt.V22bis, simulation.PCMA, 0, bt.NoLink},
		{"v32bis-linear", bt.V32bis, simulation.Linear, 0, bt.NoLink},
		{"v32bis-pcma", bt.V32bis, simulation.PCMA, 0, bt.NoLink},
		{"v32bis-pcma-echo", bt.V32bis, simulation.PCMA, .35, bt.NoLink},
		{"v32bis-pcma-echo-v42bis", bt.V32bis, simulation.PCMA, .35, bt.V42bis},
	} {
		b.Run(tc.name, func(b *testing.B) {
			line, err := simulation.NewLine(simulation.Config{
				Codec: tc.codec, EchoGain: tc.echo, EchoDelay: 20 * time.Millisecond,
			})
			if err != nil {
				b.Fatal(err)
			}
			var ends [2]bt.Modem
			var audio [2][160]int16
			var data [2][4096]byte
			var sent, received [2]int
			rng := rand.New(rand.NewSource(42))
			for i, role := range []bt.Role{bt.Originate, bt.Answer} {
				m, err := bt.New(bt.Config{Standard: tc.std, Role: role, Link: tc.link,
					Training: bt.TrainingConfig{AutoRetrain: tc.link == bt.V42bis}})
				if err != nil {
					b.Fatal(err)
				}
				defer m.Close()
				ends[i] = m
				rng.Read(data[i][:])
			}
			var buf [256]byte
			step := func() {
				for i, m := range ends {
					// Limit unacknowledged application data in each direction.
					if sent[i]-received[i] < 512 {
						at := sent[i] % len(data[i])
						n, err := m.Write(data[i][at : at+len(buf)])
						if err != nil || n != len(buf) {
							b.Fatal("write", n, err)
						}
						sent[i] += n
					}
					if err := m.Transmit(audio[i][:]); err != nil {
						b.Fatal(err)
					}
				}
				line.Process(audio[0][:], audio[1][:])
				for i, m := range ends {
					if err := m.Receive(audio[i][:]); err != nil {
						b.Fatal(err)
					}
					src := 1 - i
					at := received[src] % len(data[src])
					n, err := m.ReadAvailable(buf[:min(len(buf), len(data[src])-at)])
					if err != nil || !bytes.Equal(buf[:n], data[src][at:at+n]) {
						b.Fatalf("direction %d at byte %d: payload mismatch or read error: %v", src, received[src], err)
					}
					received[src] += n
				}
			}
			// Include link negotiation and initial data delivery in warm-up.
			for i := 0; min(received[0], received[1]) < 256; i++ {
				if i >= 750 {
					b.Fatal("no duplex data after 15 seconds")
				}
				step()
			}
			start := received
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				step()
			}
			b.StopTimer()
			for i, m := range ends {
				s := m.Stats()
				tx, _, _ := m.Config().Channels()
				if !m.Carrier() || s.TxBitRate != tx.BitRate || s.Overflows != 0 || s.Retrains != 0 ||
					(tc.link == bt.V42bis && !s.Link.TxCompression) || (b.N >= 100 && received[i] == start[i]) {
					b.Fatalf("unexpected call state: %+v", s)
				}
			}
			b.ReportMetric(100*b.Elapsed().Seconds()/(float64(b.N)*2*.020), "realtime-%/modem")
		})
	}
}
