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

The SIP tests bind local UDP sockets. The C, C++ and Python tests load
the shared library built by `make shared`. The [Rust tests](rust.md)
link a static archive built by Cargo. To isolate Python failures:

```sh
make shared
PYTHONPATH=bindings/python python3 -m unittest discover -s bindings/python -v
```

## GitHub Actions and releases

The [workflow](../.github/workflows/ci.yml) runs on branch pushes, pull
requests and version tags. You can also run it from the Actions tab. It
checks Go 1.23 without CGO, tests the CLI and bindings with stable Go,
and builds pinned versions of SpanDSP 3.1.1 and D-Modem for the
interoperability tests. The native job uploads a Linux x86-64 archive for seven days.

To publish a release, tag the commit you want to ship on `main`. For
example, for version 0.1.0:

```sh
git tag -a v0.1.0 -m "BaudTone 0.1.0"
git push origin v0.1.0
```

Only a pushed `vMAJOR.MINOR.PATCH` tag publishes a GitHub Release, and
only after all four jobs pass. The release job uses GitHub's built-in
token and the archive from the native job. No personal token is needed.

Download both release files into the same directory, then run:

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
go test -race ./sip -run 'Test(CodecNegotiation|DisjointAudioOffer|AudioOffer|G726Payloads)' -v
go test ./t38 ./fax -run 'Test(UDPTL|RelayLoss|MalformedRedundancy|Fields)' -v
```

The [SIP test](../sip/fax_test.go) makes real-time calls between Go
endpoints on both transports. The [UDPTL tests](../t38/packet_test.go)
check sequence wraparound, duplicates, malformed input and recovery.
The [relay test](../fax/terminal_test.go) drops two or three consecutive
datagrams to distinguish redundancy from ECM retransmission.
Other local tests cover mixed resolutions, missing control replies and
a 20 ms audio erasure in a multi-block ECM page.

The SIP data tests cover G.711 fallback, G.726-40 and G.722 modem calls,
rejection of incompatible offers, and compression with simultaneous RTP
digits. To check a specific local installation manually, use the
[Go/Python call](python.md#make-a-sip-call-to-go) or
[two-page fax walkthrough](fax.md#first-call-on-one-computer).
These loopback calls don't exercise an external PBX or physical modem.
The repository includes no physical modem recordings.
