# BaudTone documentation

[Project overview](../README.md) / [Manual and API reference](https://vekejsn.github.io/baudtone/index.html)

BaudTone converts bytes to telephone audio and decodes the return signal.
[Make your first call](getting-started.md) to try a simulated line and
exchange messages over SIP on one computer. You'll need Go 1.23 or later
and a source checkout. Run commands from its root unless a guide says otherwise.

| I want to… | Read |
|---|---|
| Try the modem without a phone line | [First call](getting-started.md) or [CLI commands](cli.md) |
| Run a bulletin board with multiple callers | [Dial the Go BBS](bbs.md) · [Keep posts across restarts](bbs.md#keep-posts-and-configure-the-lines) |
| Accept several calls on one SIP port | [Concurrent Go listener](sip.md#listen-for-concurrent-calls-in-go) · [Route incoming offers](sip.md#choose-the-call-type) |
| Answer callers that use different modem standards | [V.8 and legacy detection](modem.md#v8-data-calls) · [Fixed profiles](modem.md#standards-and-channels) |
| Run a modem on a small computer | [Raspberry Pi 4 setup](raspberry-pi.md) and [CPU and memory guide](performance.md) |
| Connect to an existing phone system | [PBX registration](sip.md#register-with-a-pbx) and [Hayes command port](hayes.md) |
| Read the whole manual offline | Run `make docs` with Pandoc 3.14 and Lua support. Open `build/baudtone.html` in a browser and use Find to search all chapters. |

## Language guides

Each guide sends the same binary payload (`00 41 ff`) so you can compare
results across bindings.

| Language | Setup and first program | API reference |
|---|---|---|
| [Go](go.md) | [Import the module](go.md#import-a-local-checkout) · [Drive a PCM loop](go.md#exchange-bytes-over-pcm) · [Adapt a device](go.md#use-a-blocking-stream) | [All packages](https://vekejsn.github.io/baudtone/go/index.html) · [`Modem`](https://vekejsn.github.io/baudtone/go/baudtone.html#Modem) · [`Config`](https://vekejsn.github.io/baudtone/go/baudtone.html#Config) · [`Stats`](https://vekejsn.github.io/baudtone/go/baudtone.html#Stats) |
| [C](c.md) | [Link a shared library or archive](c.md#build-and-link) · [Manage handles](c.md#handles-and-return-values) · [Make a call](c.md#use-a-sip-byte-stream) | [ABI v1 functions and types](https://vekejsn.github.io/baudtone/c/baudtone_8h.html) |
| [C++14](cpp.md) | [Build a local call](cpp.md#build-a-local-call) · [Manage lifetimes](cpp.md#ownership-and-errors) · [Use the C API](cpp.md#call-a-c-function-through-the-wrapper) | [C++ classes](https://vekejsn.github.io/baudtone/cpp/namespacebaudtone.html) |
| [Python](python.md) | [Load the binding](python.md#load-the-binding) · [Exchange bytes](python.md#transfer-binary-data-in-memory) · [Call Go](python.md#make-a-sip-call-to-go) | [`baudtone` module](https://vekejsn.github.io/baudtone/python/baudtone.html) |
| [Rust](rust.md) | [Cargo setup](rust.md#build-and-link) · [PCM loopback](../bindings/rust/examples/loopback.rs) · [Call Go](rust.md#make-a-sip-call-to-go) | [`baudtone` crate](https://vekejsn.github.io/baudtone/rust/baudtone/index.html) |

### API coverage

Choose the language by the operation you need. For example, all five
interfaces can accept a modem call, but only Go exposes the ringing offer
before pickup.

| Operation | Go | C | C++14 | Python | Rust |
|---|---|---|---|---|---|
| PCM ↔ serial bytes | `Modem` | `bt_create` | `Modem` | `Modem` | `Modem` |
| [Automatic selection](modem.md#v8-data-calls) | `bt.Auto`, optional `Config.Standards` | `BT_AUTO` | `BT_AUTO` | `bt.AUTO` | `Standard::Auto` |
| [Rate cap and carrier-loss timer](modem.md#configuration-by-language) | `SetMaxRate`, `Carrier.Loss` | `bt_line_options_t` with `_ex` | `bt_line_options_t` last argument | `max_rate=`, `carrier_loss_ms=` | `Config.max_rate`, `Config.carrier_loss_ms` |
| [LAPM and compression](modem.md#v42-and-v42bis) | `Config.Link` | `bt_create_link`, `bt_dial_link`, `bt_accept_link` | `link` argument | `link=` | `Config.link` |
| Raw bits and events | `WriteBits`, `ReadEvents` | `bt_write_bits`, `bt_next_event` | C API via `native_handle()` | `raw_bits=True`, `events()` | `raw_bits: true`, `next_event()` |
| In-band DTMF | `dtmf` | `bt_dtmf_*` | `DTMF` | `DTMF` | `Dtmf` |
| SIP data and RTP digits | `sip.Phone`, `stream.Conn` | `bt_phone_*`, `bt_call_*` | `SIP`, `Call`; C API via `native_handle()` for digits | `SIP`, `Call` | `Phone`, `Call` |
| [PBX registration](sip.md#register-with-a-pbx) | `Phone.Register` | `bt_register` | `SIP::register_contact` | `SIP.register` | `Phone::register` |
| [RTP statistics and codec changes](sip.md#rtp-timing-and-statistics) | `RTPStats`, `Renegotiate` | `bt_call_rtp_stats`, `bt_call_renegotiate` | `rtp_stats`, `renegotiate` | `rtp_stats`, `renegotiate` | `rtp_stats`, `renegotiate` |
| TIFF fax | `fax` | `bt_fax_*` | `SIP` | `SIP` | `Phone` |
| Custom fax sessions and T.38 packets | `fax.Session`, `fax.Terminal`, `t38` | File helpers only | File helpers only | File helpers only | File helpers only |

Use Go for [offer routing, raw SIP audio, tone playback and CLEARMODE](sip.md#choose-the-call-type).
The bindings expose connected modem streams and fax file transfers.
For WAV files, serial clients and simulated lines, you can also run the
[CLI](cli.md) without linking a library.

## Task guides

| Task | Guide |
|---|---|
| Recover bytes from a recording | [WAV workflow](cli.md#wav-files) |
| Compare modems under noise, delay or drift | [Benchmark](cli.md#reproduce-a-noisy-line) · [Go line simulator](cli.md#simulation-in-go) |
| Work with PCM and audio codecs | [WAV and G.711 in Go](go.md#wav-files-and-g711-samples) · [G.726 and G.722 packets](go.md#adpcm-packets) · [Line codecs](cli.md#line-codecs) |
| Dial, answer or route a SIP call | [Two-terminal example](sip.md#local-data-call) · [Offer routing](sip.md#choose-the-call-type) · [Inspect a connected call](sip.md#inspect-a-connected-call) |
| Connect a serial application to SIP | [PTY setup](hayes.md#connect-two-local-clients) · [AT commands](hayes.md#at-command-reference) |
| Generate or detect keypad digits | [WAV](cli.md#keypad-audio) · [In-band and RTP signaling](sip.md#keypad-signaling) |
| Exchange transparent 64 kbit/s data | [RFC 4040 CLEARMODE](sip.md#transparent-data-with-clearmode) |
| Send or receive a multipage TIFF | [G.711 and T.38 walkthrough](fax.md) · [Document limits](fax.md#document-requirements) |
| Embed fax processing | [File APIs](fax-api.md) · [Custom PCM and IFP loops](fax-api.md#custom-media-loops) |

## Which layer owns the clock?

| Interface | Application responsibility |
|---|---|
| PCM modem or `fax.Session` | Supply incoming samples and consume outgoing samples continuously, including silence. Sample counts advance time. |
| `simulation.Run` | Supply two fresh modems and a line. The runner advances simulated time and returns both payloads. |
| `stream.Conn` with custom audio | Provide paced, concurrent PCM reads and writes. The stream owns the modem and audio provider. |
| SIP data call | Set a setup timeout and stream I/O deadlines. SIP handles media pacing. |
| `fax.Terminal` | Call `Tick()` every 20 ms of real or simulated time and deliver ordered IFP messages. |
| Fax file helpers | Supply a phone, paths and a call timeout. Wait for completion before using the output. |

## Reference and troubleshooting

- [CLI syntax and options](cli.md) · [Modem configuration by language](modem.md#configuration-by-language)
- [Channel assignments](modem.md#standards-and-channels) · [Training and fallback](modem.md#training-and-fallback) · [V.42 and V.42bis](modem.md#v42-and-v42bis)
- [Modem diagnostics](modem.md#diagnostics) · [Go errors](go.md#handle-modem-errors) · [ABI status codes](c.md#handles-and-return-values)
- [SIP troubleshooting](sip.md#troubleshooting) · [Fax troubleshooting](fax.md#troubleshooting) · [Binding load failures](python.md#inspect-a-failed-transfer)
- [Interoperability coverage](verification.md#interoperability-coverage) · [Run the test suites](verification.md)

## Generate the API reference

Run `make docs-all` and open `build/docs/index.html` directly in a browser.
The index links the manual and all five language references. Use browser
Find in a Go package to locate a symbol, or link directly to a declaration
such as `go/baudtone-sip.html#Phone.WaitRing`.

| Target | Inputs | Output |
|---|---|---|
| `make docs` | Pandoc 3.14 with Lua and the Markdown guides | Self-contained `build/baudtone.html` |
| `make docs-api` | Go `go/doc`, Doxygen, pdoc and rustdoc | API references in `build/docs/` |
| `make docs-all` | Both toolsets | API references and a copy of the manual in `build/docs/` |

Both API targets replace `build/docs/` and check local links and assets.
They need Go 1.23+, a C compiler with cgo enabled, Cargo with rustdoc,
Doxygen and Python 3.10+ with pdoc. The build compiles the shared library for
pdoc to import. Cargo builds its own static archive.

On Linux x86-64, run `make docs-tools` once with `venv`, `curl`,
`sha256sum` and `tar` available. This installs Pandoc, Doxygen and pdoc
under `build/doc-tools/`. The documentation targets use them automatically.
`make clean` removes them along with the generated site.

On other platforms, install Pandoc 3.14 and Doxygen 1.13.2 on your path,
then install pdoc locally:

```sh
python3 -m venv build/doc-tools
build/doc-tools/bin/python -m pip install pdoc==16.0.0
make docs-all
```

Edit exported Go comments, the public headers in `include/`, Python
docstrings or Rust doc comments to update a reference. The Go index
lists library packages for the build platform, excluding `internal`
packages, commands and test-only directories.

The [documentation workflow](../.github/workflows/docs.yml) builds and
checks pull requests. To publish from `main`, set **Settings → Pages →
Build and deployment → Source** to **GitHub Actions** once. A push to
`main` or a manual run on `main` then deploys the checked site.

For Go signatures without a site build, run:

```sh
go doc . Modem
go doc ./stream Conn
go doc ./sip Phone
go doc ./sip Incoming
go doc ./fax Session
go doc ./t38 Decoder
```
