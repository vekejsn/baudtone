<img src="docs/baudtone.svg" align="right" width="96" height="96" alt="">

# BaudTone

BaudTone converts serial bytes or raw bits to telephone audio and
decodes the return signal. Use it with your own PCM buffers, a simulated
telephone line or a SIP endpoint. It also sends and receives multipage
Group 3 fax documents over G.711 and direct T.38.

[Manual and API reference](https://vekejsn.github.io/baudtone/) · [First call](docs/getting-started.md) · [CLI reference](docs/cli.md) · [Raspberry Pi](docs/raspberry-pi.md) · [CPU and memory](docs/performance.md)

## Quick start

Run these commands from the checkout with Go 1.23 or later. No phone,
sound card or SIP account is required.

```sh
go run ./examples/simulate
```

```text
Caller received "hello back", answerer received "hello" in 920ms of audio
```

The [example](examples/simulate/main.go) runs two V.23 modems through
a simulated A-law line with noise and delay. The 920 ms measures audio
time. The simulator runs without sleeping.

To try a negotiated connection with error correction and compression:

```sh
go build -o build/baudtone ./cmd/baudtone
build/baudtone loopback --standard v22bis --link v42bis
```

Look for `2400/2400 bps`, `4096 bits, 0 errors` and `V.42bis TX/RX: true/true`.
To test fallback, run the same caller against a V.22 answerer. Both
directions should switch to 1200 bit/s:

```sh
build/baudtone loopback --standard v22bis --peer v22
```

For full-duplex V.32bis at 14400 bit/s with delayed local echo:

```sh
build/baudtone loopback --standard v32bis --echo 0.35 --echo-delay 20ms
```

## Choose an interface

| What you have | Start with | What you get |
|---|---|---|
| An audio callback or PCM buffers | [Go](docs/go.md), [C](docs/c.md), [C++](docs/cpp.md), [Python](docs/python.md), [Rust](docs/rust.md) | Serial bytes or unpacked bits, carrier events and statistics |
| A WAV recording | [Encode, analyze and decode](docs/cli.md#wav-files) | A binary file or stdout |
| A SIP URI | [Make a data call](docs/sip.md#local-data-call) | A blocking byte stream with deadlines |
| Several callers sharing one SIP port | [Concurrent Go listener](docs/sip.md#listen-for-concurrent-calls-in-go) | One modem per call, optional [V.8 negotiation](docs/modem.md#v8-data-calls) and a configurable busy limit |
| A dial-in bulletin board | [Run a multi-line BBS](docs/bbs.md) | Interactive terminal, shared posts, online users and optional JSON storage |
| A serial application that issues AT commands | [Hayes modem](docs/hayes.md) | A [Windows COM port](docs/hayes.md#windows-com-ports), Unix PTY or stdin/stdout |
| A TIFF document | [Fax walkthrough](docs/fax.md) · [Fax API](docs/fax-api.md) | Confirmed pages over G.711 or direct T.38 |
| Keypad digits | [PCM tones](docs/cli.md#keypad-audio) · [RTP events](docs/sip.md#keypad-signaling) | In-band audio or RFC 4733 signaling |
| A line quality problem | [Reproduce impairments](docs/cli.md#reproduce-a-noisy-line) · [Diagnostics](docs/modem.md#diagnostics) | Bit errors, framing errors and retransmission counters |

Compare [API coverage by language](docs/README.md#api-coverage) or check
[which features have been tested against other implementations](docs/verification.md#interoperability-coverage).

## Build

The Go core has no networking or audio-device dependencies and runs
with `CGO_ENABLED=0`. The optional `sip` package uses Diago and sipgo.
The C, C++, Python and Rust bindings require a C compiler to build the
native library. The [Rust crate](bindings/rust/) builds and links the Go
archive automatically with Cargo.

| Target | Output |
|---|---|
| `make cli` | `build/baudtone` |
| `make shared` | `build/libbaudtone.so` on Linux or `.dylib` on macOS |
| `make static` | `build/libbaudtone.a` |
| `make docs` | Offline manual at `build/baudtone.html` (requires Pandoc 3.14 with Lua) |
| `make docs-tools` | Local Pandoc, Doxygen and pdoc installation on Linux x86-64 |
| `make docs-api` | [Generated API references](docs/README.md#generate-the-api-reference) for Go, C, C++, Python and Rust at `build/docs/index.html` |
| `make docs-all` | Manual and API references together at `build/docs/index.html`, with local links checked |
| `make candidate` | Local Linux x86-64 bundle, Windows and macOS CLIs and checksums in `build/rc/` (run on Linux x86-64) |
| `make clean` | Removes generated binaries, libraries, headers, Python caches and the Rust target directory |

The module path is `baudtone`. See [import a local checkout](docs/go.md#import-a-local-checkout)
for use in another Go project and [build and link](docs/c.md#build-and-link)
for native compiler flags.

## Protocol support

| Area | Support | Details |
|---|---|---|
| Automatic selection | V.8 data calls and legacy fallback over 8 kHz audio | [Call negotiation](docs/modem.md#v8-data-calls) |
| Data modems | V.21, V.23 in either direction, Bell 103, V.22, Bell 212A, V.22bis, V.32 and V.32bis up to 14400 bit/s | [Rates and frequencies](docs/modem.md#standards-and-channels) |
| Reliable data | V.42 LAPM, optional V.42bis compression and V.32bis retraining | [Retraining](docs/modem.md#v32bis-retraining) · [Link requirements](docs/modem.md#v42-and-v42bis) |
| Go audio codecs and simulated lines | G.711 A-law and µ-law, G.726 at 16/24/32/40 kbit/s, G.722 at 48/56/64 kbit/s | [Go packet API](docs/go.md#adpcm-packets) · [Test a codec](docs/cli.md#line-codecs) |
| SIP media | PCMA and PCMU by default, optional L16/8000 mono, G.726 and G.722, RFC 4733, RFC 4040 CLEARMODE, direct T.38 | [Codec negotiation](docs/sip.md#codec-negotiation) · [Call types](docs/sip.md#choose-the-call-type) |
| SIP endpoint | Registration and OPTIONS keepalives, audio re-INVITEs, RTP jitter buffering and clock recovery | [Register with a PBX](docs/sip.md#register-with-a-pbx) · [RTP timing](docs/sip.md#rtp-timing-and-statistics) |
| Group 3 fax | V.27ter, V.29, V.17 up to 14400 bit/s, MH/MR/MMR and ECM | [Negotiation](docs/fax.md#fax-negotiation) |

T.38 requires an initial SIP image offer. For a route that starts in
voice mode and expects a re-INVITE, see [transport selection](docs/fax.md#choosing-the-transport).

## Verification

```sh
CGO_ENABLED=0 go test ./...
make check
make check-rust
make interop
make interop-dmodem
```

`make check` runs Go race tests, native loopbacks and Python tests.
Run `make check-rust` with Rust 1.72+ to test the Rust bindings.
`make interop` adds independent SpanDSP checks. `make interop-dmodem`
tests V.22bis, V.32 and V.32bis against the standalone C++ D-Modem peer. See
[test prerequisites and coverage](docs/verification.md) for what each
suite exercises.

For longer runs, `make soak` checks 1 MiB per direction and SIP call
cleanup. `make endurance` transfers 10 MiB and 100 MiB per direction
with forced retraining. `make check-pbx` runs real-time calls and WAV
replay through isolated Asterisk and FreeSWITCH containers.

[GitHub Actions](.github/workflows/ci.yml) runs the Go, bindings,
SpanDSP and D-Modem checks on pushes and pull requests. Run the longer
soak, endurance and PBX tests separately. [Version tags](docs/verification.md#github-actions-and-releases)
publish the tested Linux x86-64 build and its SHA-256 checksum.

## License

BaudTone is licensed under the [GNU General Public License, version 3 only](LICENSE)
(`GPL-3.0-only`).
