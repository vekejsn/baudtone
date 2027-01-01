# CPU and memory guide

[Documentation](README.md) / Reference / Performance

For a deployment decision, measure a busy modem on the target machine.
The CLI's `benchmark` command checks payload integrity across a simulated
line. The Go benchmarks below measure processing cost after training.
If you're using a Pi, [build the standalone benchmark](raspberry-pi.md#build-and-copy-the-programs)
and run it on the board.

## Measure a transfer

Run this from the source checkout:

```sh
go test -run '^$' -bench '^BenchmarkTransfer$' -cpu=1 -benchtime=5000x -count=3 .
```

Each iteration processes 160 samples of 8 kHz audio in each direction.
Both endpoints transmit different seeded byte streams and compare received
bytes against the original data. Timing starts after each has delivered
at least 256 bytes. A run of 5,000 blocks covers 100 seconds of audio.

| Output | How to read it |
|---|---|
| `ns/op` | Elapsed nanoseconds for **both** endpoints to process one 20 ms block, including line simulation and byte checks. |
| `realtime-%/modem` | Percentage of the 20 ms budget used by one endpoint on average. Divide `ns/op` by 400,000 to check the figure. |
| `B/op`, `allocs/op` | Average heap allocation per timed iteration. Setup and training happen outside the timer. |

For example, `87488 ns/op` means 43.7 µs per endpoint, or about 0.219%
of the available time. That average can't tell you whether an individual
audio callback missed a deadline. Socket I/O and OS scheduling on a live
call can introduce delays even when the average is low.

## Concurrent calls

On Linux, run all three pair counts with:

```sh
go test -run '^$' -bench '^BenchmarkConcurrentCalls$' -benchtime=500x -count=3 .
```

Each worker owns one caller, one answerer and a PCMA line with a 20 ms
echo at gain 0.35. After training, the workers start together and process
10 seconds of audio each. The 100-pair case runs 200 endpoints, without
LAPM, SIP or application payloads.

Use `cpu-ns/modem-block` for CPU cost. Parallel workers can finish in less
wall time than the CPU time they consume. For example, 60,900 CPU ns per
endpoint per block gives this estimate for 100 **local endpoints**:

```text
100 × 60,900 ns / 20,000,000 ns = 0.3045 CPU cores
```

`heap-B/modem` includes each endpoint's share of the simulator. For live
calls, measure process memory with your transport and application running.
Check [RTP statistics](sip.md#rtp-timing-and-statistics) during the run:
a rising `MissingSamples` count warrants investigation even if the CPU
has room for more work.

## Memory per modem

```sh
go test -run '^$' -bench '^BenchmarkModemStorage$' -benchmem .
```

This benchmark measures one caller with default queues and no link layer.
On Linux amd64 with Go 1.24.13, V.32bis allocated 44,800 bytes at creation
and zero on reset. V.22bis allocated 35,600 bytes at creation and 12,432
on reset. Shared tables initialize once per process.

ARM64 allocation profiles through connection setup averaged **42.8 KiB**
per V.32bis endpoint across both roles and **84.1 KiB** with V.42bis at
2,048 codes in each direction. These numbers exclude the transport and
Go runtime. All five ARM64 transfer cases reported zero steady-state
allocations per block.

| What you can change | Effect |
|---|---|
| Serial queues | `BufferSize: 2048` in Go or `--buffer-size 2048` in Hayes mode saves 12 KiB per modem over the 8,192-byte default per direction. Drain reads frequently and retry partial writes. |
| Link mode | Use `v42` if you need error correction alone. `v42bis` adds a 4–16 KiB dictionary per enabled direction, depending on negotiation. |
| Audio pacing | Alternate transmit and receive in blocks of up to 160 samples. A transmit lead beyond 1,024 samples causes the V.32 pump to allocate a larger reference ring. |

For example, 100 endpoints at 84.1 KiB each account for about 8.2 MiB of
modem allocations. A 100 MiB endurance test needs much more memory because
it keeps both original payloads and both received copies for comparison.

## Raspberry Pi 4 estimates

These are **estimates from ARM64 instruction counts**, not timings from
a physical Raspberry Pi. We ran a Go 1.24.13 Linux ARM64 build under QEMU
8.2.2 with `-cpu cortex-a72`. A temporary plugin counted guest instructions
in executed translation blocks across 500 timed iterations. We divided
by 500 and by two endpoints. Emulator wall time measures the host.

| Busy full-duplex connection | Instructions per endpoint per 20 ms | Estimated share of one core |
|---|---:|---:|
| V.22bis, PCMA | 202,070 | 0.67% |
| V.32bis, linear PCM | 386,258 | 1.29% |
| V.32bis, PCMA without echo | 394,612 | 1.32% |
| V.32bis, PCMA with echo | 457,323 | 1.52% |
| V.32bis, PCMA with echo, V.42bis and retraining enabled | 541,271 | 1.80% |

The table assumes a 1.5 GHz clock and one instruction per cycle (IPC).
For the last row, `541271 / (1500000000 × 0.020 × IPC)` gives the fraction
of a core. At 0.5 IPC the estimate rises to 3.61%; at 1.5 IPC it drops
to 1.20%. These examples show sensitivity to IPC. They aren't measured
bounds or a maximum call count.

The echo cases use one reflection at gain 0.35 after 20 ms. Widely spaced
reflections can require the full filter. No retrains occurred during the
timed blocks. For board measurements, follow [the Pi walkthrough](raspberry-pi.md#measure-one-busy-endpoint).

## Reference measurements

The following comparisons used Go 1.24.13 on a Linux x86-64 Core i5-1235U.
Compare builds **within a table**. Clock speed and concurrent work changed
between runs, and the busy transfer benchmark does more work than a clean
PCM loop.

### Active transfers and packet handling

Five alternating runs per build on one performance core gave these medians.
Each transfer ran for 7,000 blocks. The packet benchmarks ran 500,000
iterations and the decoder processed two million symbols.

| Measurement | Before adaptive echo and DSP changes | After |
|---|---:|---:|
| V.32bis linear PCM, both ends per 20 ms | 58.2 µs | 51.9 µs |
| V.32bis PCMA with echo, both ends per 20 ms | 89.4 µs | 65.1 µs |
| Same with V.42bis and retraining enabled | 113.3 µs | 87.5 µs |
| Viterbi at 14,400 bit/s, per symbol | 161 ns | 126 ns |
| PCMA packet encode and decode | 636 ns | 274 ns |
| PCMU queue, decode and PCM delivery | 432 ns | 179 ns |

Across all cores, the 100-pair benchmark went from 86.5 to 60.9 µs
of CPU time per modem per block. Live heap including the simulator fell
from 54.4 to 45.0 KiB per modem. In the ARM64 run with echo and V.42bis,
the instruction count fell from 782,220 to 541,271 per modem per block.

### Earlier decoder and simulator changes

The clean test used seven runs of 20,000 blocks pinned to one performance
core. The 100-pair test used five runs of 500 blocks across all cores.

| Measurement | Before | After |
|---|---:|---:|
| Clean V.32bis, elapsed time per block for both ends | 83.8 µs | 53.5 µs |
| 100 pairs with echo, CPU time per modem per block | 123.0 µs | 89.8 µs |
| 100 pairs with echo, live heap per modem including simulator | 129.6 KiB | 54.4 KiB |

Most of that heap reduction came from the fixed-clock simulator, which
now reserves an extra second of audio only when clock drift is enabled.
Allocation profiles for `baudtone.New` alone averaged 59,456 and 53,440
bytes per V.32bis modem respectively, across both roles.

## What the optimizations change

* **Echo cancellation.** During single talk the [canceller](../dsp/echo.go)
  trains 256 taps covering 32 ms, then trains 64 taps around the strongest
  reflection. It compares prediction errors after convergence. A-law
  silence decodes to ±8, so a nonzero sample alone doesn't justify
  cancellation. The modem holds the selected coefficients during duplex
  data and reevaluates the path when it retrains.
* **Trellis decisions.** The [Viterbi decoder](../internal/burst/trellis.go)
  uses a lookup grid for unambiguous constellation regions. At boundaries
  it searches the relevant points and preserves tie order. Each destination
  compares four predecessor paths. The [reference test](verification.md#dsp-reference-checks)
  checks immediate decisions and delayed output.
* **Pulse shaping and timing.** The [QAM filters](../internal/burst/pulse.go)
  share carrier rotations and pulse tables. Symmetric tap pairs reduce
  multiplications. At 2,400 baud, a 256-sample history covers acquisition
  and cubic interpolation; the slower V.27ter rates use 512 samples.
* **RTP playout.** The [queue](../sip/playout.go) reuses payload buffers.
  In-order arrivals append in constant time. Reordered packets move slot
  indices, and decoding waits until playout to preserve ADPCM history.
  A scheduled reader sleeps until its next deadline rather than waking
  for every arriving packet.

For the component benchmarks and reliability checks, see
[verification](verification.md#steady-state-benchmarks) and the
[continuous transfer tests](verification.md#long-transfers).
