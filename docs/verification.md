# Tests and interoperability

[Documentation](README.md) / Reference / Verification

Run these commands from the checkout. Choose a suite based on which
boundary you need to check.

| Command | Requirements | Scope |
|---|---|---|
| `CGO_ENABLED=0 go test ./...` | Go 1.23+ | Go packages, including simulation, SIP loopback and fax, without native bindings |
| `make check` | Go race detector, CGO, C11 and C++14 compilers, Python 3 | Go race tests, local SIP and PTY tests, C/C++ loopbacks, Python binding tests |
| `make check-rust` | Rust and Cargo 1.72+, Go 1.23+, CGO, C compiler | Rust PCM loopback, fallback, events, raw bits, DTMF, SIP streams and fax file errors |
| `make interop` | CGO, C compiler, Python 3.9+, compatible SpanDSP shared library | Cross-implementation checks for G.726, G.722, data modems, DTMF, reliable links and fax |
| `make interop-dmodem` | Unix, Go and the C++ `dmodem-cpppeer` executable | V.22bis, V.32, all five V.32bis rates, fallback and delayed echo, in both call roles |
| `make soak` | Go 1.23+ | Six simulated calls with 1 MiB per direction, including two retrains in one call |
| `make soak-dmodem` | Same as `make interop-dmodem` | 1 MiB each way against D-Modem in both roles |
| `make endurance` | Go 1.23+, about 400 MiB for payload buffers | Continuous 10 MiB and 100 MiB transfers each way with retraining |
| `make check-pbx` | Go, Docker with Linux x86-64 containers | V.32bis through Asterisk and FreeSWITCH, registration renewal and recording replay |

The SIP tests bind local UDP sockets. The C, C++ and Python tests load
the shared library built by `make shared`. The [Rust tests](rust.md)
link a static archive built by Cargo. To isolate Python failures:

```sh
make shared
PYTHONPATH=bindings/python python3 -m unittest discover -s bindings/python -v
```

## GitHub Actions and releases

For a local candidate on Linux x86-64, run `make candidate` and verify
with `(cd build/rc && sha256sum --check SHA256SUMS)`. This builds the
Linux bundle plus standalone Windows x86-64 and macOS Intel and Apple
silicon CLIs. Cross-compilation does not run the binaries on those systems.

The [workflow](../.github/workflows/ci.yml) runs on branch pushes, pull
requests and version tags. You can also run it from the Actions tab. It
checks Go 1.23 without CGO, tests the CLI and bindings with stable Go,
and builds pinned versions of SpanDSP 3.1.1 and D-Modem for the
interoperability tests. The Linux and Windows jobs upload their x86-64
archives for seven days. The [Windows ZIP](hayes.md#windows-com-ports)
contains the modem CLI, the BBS and their setup guides.

The Windows job tests concurrent binary I/O and cancellation using a
local byte pipe. To run that test with a dedicated null-modem pair,
close other programs using the pair and run in PowerShell:

```powershell
$env:BAUDTONE_COM_A = 'COM10'
$env:BAUDTONE_COM_B = 'COM11'
go test -count=1 -timeout 20s -run TestCOMDuplexAndClose ./hayes
```

To publish a release, tag the commit you want to ship on `main`. For
example, for version 0.1.0:

```sh
git tag -a v0.1.0 -m "BaudTone 0.1.0"
git push origin v0.1.0
```

Only a pushed `vMAJOR.MINOR.PATCH` tag publishes a GitHub Release, and
only after all test jobs pass. The release job uses GitHub's built-in
token and the two archives. No personal token is needed.

Download both archives and `SHA256SUMS` into the same directory. To
verify them and extract the Linux build, run:

```sh
sha256sum --check SHA256SUMS
tar -xzf baudtone-linux-amd64.tar.gz
cd baudtone-linux-amd64
build/baudtone standards
```

The archive includes the CLI, shared and static libraries, C and C++
headers, and Python and Rust bindings. Set `PYTHONPATH="$PWD/bindings/python"`
for Python. For Rust, point your path dependency at `bindings/rust` and
set `BAUDTONE_LIB_DIR="$PWD/build"` to use the included archive.

## Interoperability coverage

Use this table to distinguish a complete data call from a check of one
protocol stage. The tests use software peers and simulated lines. They
don't certify ITU conformance or compatibility with a physical modem.

| Feature | Independent check | What the check establishes |
|---|---|---|
| V.8 | [SpanDSP](#spandsp) | Menu exchange in both roles for the V.22 family. The [BaudTone pair tests](../v8_test.go) cover the other families and legacy detection. |
| V.22bis, V.32 and V.32bis | [D-Modem](#d-modem) | Bidirectional bytes, negotiated rates and fallback with error correction off. |
| V.42 and V.42bis | [SpanDSP](#spandsp) | LAPM over V.22bis and separate compression codec tests. The peer does not negotiate compression in these calls. |
| SIP modem calls | [Asterisk and FreeSWITCH](#pbx-calls) | Two BaudTone endpoints through a PCMA bridge, including V.32bis with V.42bis. |
| Group 3 fax | [SpanDSP](#spandsp) | G.711 page comparisons and direct T.38 IFP exchange. [Local SIP tests](#local-integration-checks) exercise the call transports. |

## Independent checks

Neither peer is required by the Go library or CLI.

### D-Modem

The [D-Modem test](../tests/dmodem_test.go) exchanges 160-sample
blocks of 8 kHz linear PCM with the standalone C++ modem. A separate
socket carries serial data. The test compares 512 bytes in each direction
and checks the reported rates with error correction disabled. It runs
V.22bis at 2400 bit/s, V.32 at 4800 and 9600 bit/s and V.32bis at 4800,
7200, 9600, 12000 and 14400 bit/s, as caller and answerer. Mixed V.32bis
and V.32 calls check fallback to 9600 bit/s with either modem setting
the cap. The echo cases at 9600 and 14400 bit/s return half of BaudTone's
transmitted amplitude to its receiver after 20 ms.

Build the same peer as CI from the BaudTone checkout with Git, CMake
and a C/C++ toolchain:

```sh
work=$(mktemp -d)
git clone --filter=blob:none https://github.com/D-Modem/D-Modem "$work/peer"
git -C "$work/peer" checkout 6d465210f18709caad45d9f8804e2a616ff9efea
git clone --filter=blob:none https://github.com/D-Modem/dmodem-go "$work/tools"
git -C "$work/tools" checkout f724a1326307c4753232ed7de84dd5c61a100f5a
cmake -S "$work/tools/tools" -B "$work/out" -DCMAKE_BUILD_TYPE=Release \
  -DDMODEM_SOURCE="$work/peer"
cmake --build "$work/out" -j4 --target dmodem-cpppeer
DMODEM_CPPPEER="$work/out/dmodem-cpppeer" make interop-dmodem
```

The second checkout supplies the C adapter and build scripts. The peer
runs as a separate process. These tests cover software interoperability;
they don't establish physical modem compatibility or full ITU conformance.

### SpanDSP

The tests use `ctypes`; the reference environment uses
`libspandsp.so.4`. Run individual groups with:

```sh
make shared
PYTHONPATH=bindings/python python3 tests/spandsp.py -v
go test -tags interop -count=1 ./v42bis ./fax -v
go test -tags interop -count=1 ./tests -run TestADPCMSpanDSP -v
```

| Area | What the comparison covers |
|---|---|
| [ADPCM codecs](../tests/adpcm_test.go) | Every encoded byte and reconstructed sample for 16384 input samples per case. Four G.726 rates in both RFC 3551 and AAL2 packing, three G.722 rates in both 8 kHz low-band and 16 kHz wideband modes. |
| [Data modems](../tests/spandsp.py) | Six FSK channel presets at 8 kHz, bidirectional 8N1 data, V.22/V.22bis training, negotiated 1200/2400 bit/s and fallback in both roles |
| V.8 | ANSam and CM/JM/CJ exchange with SpanDSP as caller and answerer, restricted to the V.22 family |
| DTMF | All 16 keys with Go generating and SpanDSP detecting, then the reverse |
| Reliable links | LAPM over V.22bis in both roles; separate V.42bis codec exchanges at 512/6 and 2048/32 dictionary profiles |
| [G.711 fax modem path](../fax/interop_test.go) | Two distinct pages compared pixel by pixel in both directions at all eight modulation/rate combinations, MH/MR/MMR, fallback and selective ECM recovery |
| [T.38 terminal](../fax/terminal_interop_test.go) | Direct IFP exchange in both directions, version 0 with ECM and version 1 without ECM |

The Bell 212A case uses a V.22 peer. It doesn't establish compatibility
with a second Bell 212A implementation. The standalone V.42bis codec
checks don't establish negotiated compression with SpanDSP.

## Local integration checks

```sh
go test -race ./sip -run TestFaxCall -v
go test -race ./sip -run 'Test(CodecNegotiation|DisjointAudioOffer|AudioOffer|L16Payload|G726Payloads)' -v
go test -race ./sip -run 'Test(Register|Reinvite|ModemToneSwitch|Playout)' -v
go test . -run 'TestV32bis(Retrain|NoiseFallback)' -v
go test ./t38 ./fax -run 'Test(UDPTL|RelayLoss|MalformedRedundancy|Fields)' -v
```

The [SIP test](../sip/fax_test.go) makes real-time calls between Go
endpoints on both transports. The [UDPTL tests](../t38/packet_test.go)
check sequence wraparound, duplicates, malformed input and recovery.
The [relay test](../fax/terminal_test.go) drops two or three consecutive
datagrams to distinguish redundancy from ECM retransmission.
Other local tests cover mixed resolutions, missing control replies and
a 20 ms audio erasure in a multi-block ECM page.

The SIP data tests cover G.711 fallback, L16, G.726-40 and G.722 modem calls,
rejection of incompatible offers, and compression with simultaneous RTP
digits. To check a specific local installation manually, use the
[Go/Python call](python.md#make-a-sip-call-to-go) or
[two-page fax walkthrough](fax.md#first-call-on-one-computer).
These loopback calls don't exercise a PBX. Use the separate
[PBX tests](#pbx-calls) below. Physical modem recordings aren't included.

`TestV32bisRetrain` adds one-sided noise twice on a delayed G.711 line
with local echo. It checks both roles, rate fallback to 12000 and then
9600 bit/s, and byte-for-byte V.42bis delivery in both directions. It
then resets the same pair with pending data and checks a new call at
14400 bit/s on a clean line.
`TestModemToneSwitch` starts a real-time call on G.726-40 and checks
that a 2100 Hz answer tone triggers a switch to PCMA before data transfer.
It repeats the call on L16 with the same detector enabled and checks
that the modems exchange data at 14,400 bit/s without a codec change.
`TestRegister` uses a local digest challenge and short contact lifetime
to exercise refresh, OPTIONS and contact-specific removal.
`TestPlayoutDriftWithJitter` simulates ten minutes in each clock direction
with ±200 ppm drift, up to 30 ms arrival jitter and a 60 ms playout buffer.
It repeats both schedules with 1% random packet loss and checks the exact
number of missing samples. `TestRegisterOutage` drops OPTIONS responses,
checks the timeout, then registers again on the same phone.

## PBX calls

`make check-pbx` runs a Go test binary inside each pinned container from
[tests/pbx](../tests/pbx/) with Docker networking disabled. Both SIP
endpoints and the PBX communicate over the container's loopback interface.
The first run may download images. For one PBX, run
`sh tests/pbx/run.sh asterisk` or `sh tests/pbx/run.sh freeswitch`.

Asterisk authenticates the answering phone and routes the call after
the initial four-second registration lifetime. FreeSWITCH uses a fixed
destination. Both bridge PCMA through the PBX. The first call checks
1,024 bytes each way at 14,400 bit/s with V.42bis. The second records
received V.22bis audio in a temporary WAV, then starts a fresh receiver
and verifies the decoded bytes. These are software PBX recordings.

## SIPp echo check

Start SIPp in one terminal:

```sh
sipp -sn uas -i 127.0.0.1 -p 15908 -mi 127.0.0.1 -mp 17164 -rtp_echo -m 1
```

In another terminal, run:

```sh
BAUDTONE_SIPP_URI=sip:echo@127.0.0.1:15908 go test -race ./sip -run '^TestSIPpEcho$' -count=1 -v
```

The test compares ten packets against the expected PCMU round trip and
hangs up. Set `BAUDTONE_SIPP_BIND` to the local interface IP for a remote
server. Without `BAUDTONE_SIPP_URI`, the test skips.

## Modem and RTP scenarios

Run `make scenarios` for both sweeps. To repeat just one line profile:

```sh
go test -tags scenarios -count=1 -v -run '^TestLineScenarios$/^loss-0[.]5%$/^v22bis$' ./tests
```

The [line sweep](../tests/scenarios_test.go) starts with two BaudTone
modems, band-limited PCMA, 60 ms one-way delay, 30 dB SNR and 40 ppm
clock drift. It varies the modem profile, error correction, codec, delay,
noise, drift, echo and loss. Random loss affects 20 ms blocks independently
in each direction. The outage cases silence both directions once, ten
seconds into the call. Compare `outage-200ms` (60 ms carrier-loss timer)
with `outage-200ms-extended` (250 ms on both receivers, as in the BBS).

`exact` counts calls that delivered both random payloads byte for byte
(30 trials of 8 KiB each way, or 10 of 128 KiB for `long`).
`failedAfterData` counts failures where either receiver delivered at least
one byte. Median simulated duration, total retransmissions and caller
transmit rates cover exact calls only. Some stress cases deliberately
lose every call. Check the counts even when the suite passes.

The separate [RTP sweep](../sip/scenarios_test.go) replays the same ten
minutes of PCMA packets at four playout delays. It adds 0–10 ms of arrival
variation, with an extra 40 ms on 120 packets and 80 ms on 30 others.
All packets arrive, so gaps measure late delivery alone. Neither sweep
exercises a physical modem or an ATA.

## Long transfers

```sh
make soak
DMODEM_CPPPEER="$work/out/dmodem-cpppeer" make soak-dmodem
```

Each call sends different seeded payloads simultaneously and checks
1,048,576 bytes in each direction. These tests run faster than real time.
The default test suite skips them.

`make soak` covers V.32bis over G.726-40 and G.722-64, a 9600 bit/s cap
over G.726-32, and V.42bis transfers over impaired PCMU and PCMA lines.
The [retraining case](../tests/soak_test.go) injects noise at the caller
after 256 KiB and at the answerer after 768 KiB. Both modems must finish
at 9600 bit/s with compression active and all data acknowledged.

`make endurance` repeats that scenario at 10 and 100 MiB each way,
injecting noise at 25% and 75% of each transfer. On a Core i5-1235U
the 100 MiB case took 350 seconds for 22 h 46 min of simulated audio.
Both endpoints retrained twice, with 18 retransmissions in total.
The tests compare the complete payloads in memory.

`make soak` also opens and closes 24 SIP audio calls after a warmup.
It measures live heap and goroutine counts again after the SIP transaction
timers expire. Run only this check with
`go test -tags soak -run TestMediaLifecycle -count=1 -v ./sip`.

For `make soak-dmodem`, [build the independent peer](#d-modem) first.
Each V.32bis call runs at 14400 bit/s with 20 ms local echo and error
correction disabled. Both ends feed and drain their serial queues during
the call so the transfer can exceed the modem buffer size.

## DSP reference checks

`go test ./internal/burst` compares the V.17 and V.32 family decoder
against a full constellation search with independent survivor histories.
It checks distances, tie breaking, immediate decisions and delayed words
for 48,100 symbols across all four coded widths. The matched filter test
compares the symmetric implementation with direct convolution at 1200,
1600 and 2400 baud, allowing for floating-point summation order.

`go test ./dsp ./modulation/v32` checks echo bypass for A-law silence,
short-filter selection at either end of the delay range and full-filter
selection for two separated reflections. It also compares echo history
for sample-at-a-time processing and transmit leads up to 4096 samples.

## Steady-state benchmarks

```sh
go test -run '^$' -bench . -benchmem ./internal/burst
go test -run '^$' -bench . -benchmem . ./sip
```

`BenchmarkViterbi` measures one decoded symbol at each bit rate. It
adds seeded noise because ideal symbols lie on grid lines and would
always trigger the full search. `BenchmarkMatched` measures one PCM
sample at each baud rate.

`BenchmarkDuplex` processes 20 ms of PCM at both ends after training.
The SIP benchmarks measure packet coding and queued PCM delivery without
socket I/O. Use `allocs/op` to check for new allocations in these paths.

For active payloads use `BenchmarkTransfer`. See the [CPU and memory
guide](performance.md) for commands, units, [concurrent call tests](performance.md#concurrent-calls)
and [reference measurements](performance.md#reference-measurements).

### Raspberry Pi 4 (64-bit Linux)

Follow the [Pi walkthrough](raspberry-pi.md) to cross-compile and run
the benchmark on a board. See [ARM64 estimates](performance.md#raspberry-pi-4-estimates)
for the instruction counts, assumptions and limits of emulation.

## Protocol round trips

```sh
go test -run '^$' -fuzz FuzzAudioMapping -fuzztime=10s ./sip
go test -run '^$' -fuzz FuzzRedundantIFP -fuzztime=10s ./t38
```

These vary SDP payload mappings and T.38 field contents, checking codec
selection and exact redundant packet recovery across sequence wrap.
