//go:build linux

package baudtone_test

import (
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	bt "baudtone"
	"baudtone/simulation"
)

// Each worker owns a complete call, including both echo paths. Measure
// process CPU separately from elapsed time so parallelism doesn't hide cost.
func BenchmarkConcurrentCalls(b *testing.B) {
	cpu := func() time.Duration {
		var ts unix.Timespec
		if err := unix.ClockGettime(unix.CLOCK_PROCESS_CPUTIME_ID, &ts); err != nil {
			b.Fatal(err)
		}
		return time.Duration(ts.Nano())
	}
	heap := func() int64 {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return int64(m.HeapAlloc)
	}
	for _, calls := range []int{10, 50, 100} {
		b.Run(fmt.Sprint(calls), func(b *testing.B) {
			var ready, done sync.WaitGroup
			ready.Add(calls)
			done.Add(calls)
			start := make(chan struct{})
			before := heap()
			for range calls {
				go func() {
					defer done.Done()
					a, err := bt.New(bt.Config{Standard: bt.V32bis})
					if err != nil {
						ready.Done()
						b.Error(err)
						return
					}
					defer a.Close()
					z, err := bt.New(bt.Config{Standard: bt.V32bis, Role: bt.Answer})
					if err != nil {
						ready.Done()
						b.Error(err)
						return
					}
					defer z.Close()
					line, err := simulation.NewLine(simulation.Config{Codec: simulation.PCMA, EchoGain: .35, EchoDelay: 20 * time.Millisecond})
					if err != nil {
						ready.Done()
						b.Error(err)
						return
					}
					var x, y [160]int16
					step := func() bool {
						if a.Transmit(x[:]) != nil || z.Transmit(y[:]) != nil {
							return false
						}
						line.Process(x[:], y[:])
						return a.Receive(x[:]) == nil && z.Receive(y[:]) == nil
					}
					for i := 0; !a.Carrier() || !z.Carrier(); i++ {
						if i >= 500 || !step() {
							ready.Done()
							b.Error("training failed")
							return
						}
					}
					ready.Done()
					<-start
					for range b.N {
						if !step() {
							b.Error("PCM exchange failed")
							return
						}
					}
					if !a.Carrier() || !z.Carrier() {
						b.Error("lost carrier")
					}
				}()
			}
			ready.Wait()
			live := heap() - before
			b.ResetTimer()
			c := cpu()
			close(start)
			done.Wait()
			used := cpu() - c
			b.StopTimer()
			b.ReportMetric(float64(live)/float64(2*calls), "heap-B/modem")
			b.ReportMetric(float64(used.Nanoseconds())/float64(2*calls*b.N), "cpu-ns/modem-block")
		})
	}
}
