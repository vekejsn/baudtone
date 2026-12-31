# Tests and interoperability

[Documentation](README.md) / Reference / Verification

Run these commands from the checkout. Choose a suite based on which
boundary you need to check.

| Command | Requirements | Scope |
|---|---|---|
| `CGO_ENABLED=0 go test ./...` | Go 1.23+ | Go packages, including simulation, SIP loopback and fax, without native bindings |
| `make check` | Go race detector, CGO, C11 and C++14 compilers, Python 3 | Go race tests, local SIP and PTY tests, C/C++ loopbacks, Python binding tests |
| `make check-rust` | Rust and Cargo 1.72+, Go 1.23+, CGO, C compiler | Rust PCM loopback, fallback, events, raw bits, DTMF, SIP streams and fax file errors |
| `make interop` | CGO, C compiler, Python 3.9+, compatible SpanDSP shared library | Cross-implementation checks for data modems, DTMF, reliable links and fax |

The SIP tests bind local UDP sockets. The C, C++ and Python tests load
the shared library built by `make shared`. The [Rust tests](rust.md)
link a static archive built by Cargo. To isolate Python failures:

```sh
make shared
PYTHONPATH=bindings/python python3 -m unittest discover -s bindings/python -v
```

## Independent checks

SpanDSP serves as the peer. The normal Go library and CLI don't require
it. The tests use `ctypes`; the reference environment uses
`libspandsp.so.4`. Run individual groups with:

```sh
make shared
PYTHONPATH=bindings/python python3 tests/spandsp.py -v
go test -tags interop -count=1 ./v42bis ./fax -v
```

| Area | What the comparison covers |
|---|---|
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
go test ./t38 ./fax -run 'Test(UDPTL|RelayLoss|MalformedRedundancy|Fields)' -v
```

The [SIP test](../sip/fax_test.go) makes real-time calls between Go
endpoints on both transports. The [UDPTL tests](../t38/packet_test.go)
check sequence wraparound, duplicates, malformed input and recovery.
The [relay test](../fax/terminal_test.go) drops two or three consecutive
datagrams to distinguish redundancy from ECM retransmission.
Other local tests cover mixed resolutions, missing control replies and
a 20 ms audio erasure in a multi-block ECM page.

The SIP data tests cover negotiated compression with simultaneous RTP
digits. To check a specific local installation manually, use the
[Go/Python call](python.md#make-a-sip-call-to-go) or
[two-page fax walkthrough](fax.md#first-call-on-one-computer).
These loopback calls don't exercise an external PBX or physical modem.
The repository includes no physical modem recordings.
