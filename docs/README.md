# BaudTone documentation

[Project overview](../README.md) / Documentation

BaudTone converts bytes to telephone audio and decodes the return signal.
[Make your first call](getting-started.md) to try a simulated line and
exchange messages over SIP on one computer. You'll need Go 1.23 or later
and a source checkout. Run commands from its root unless a guide says otherwise.

| I want to… | Read |
|---|---|
| Try the modem without a phone line | [First call](getting-started.md) or [CLI commands](cli.md) |
| Run a modem on a small computer | [Raspberry Pi 4 setup](raspberry-pi.md) and [CPU and memory guide](performance.md) |
| Connect to an existing phone system | [PBX registration](sip.md#register-with-a-pbx) and [Hayes command port](hayes.md) |
| Read the whole manual offline | Run `make docs` with Pandoc 3.14 and Lua support. Open `build/baudtone.html` in a browser and use Find to search all chapters. |

## Language guides

Each guide sends the same binary payload (`00 41 ff`) so you can compare
results across bindings.

| Language | Setup and first program | API reference |
|---|---|---|
| [Go](go.md) | [Import the module](go.md#import-a-local-checkout) · [Drive a PCM loop](go.md#exchange-bytes-over-pcm) · [Adapt a device](go.md#use-a-blocking-stream) | [`Modem`](../modem.go) · [`Config`](../config.go) · [`Stats`](../events.go) |
| [C](c.md) | [Link a shared library or archive](c.md#build-and-link) · [Manage handles](c.md#handles-and-return-values) · [Make a call](c.md#use-a-sip-byte-stream) | [ABI v1 header](../include/baudtone.h) |
| [C++14](cpp.md) | [Build a local call](cpp.md#build-a-local-call) · [Manage lifetimes](cpp.md#ownership-and-errors) · [Use the C API](cpp.md#call-a-c-function-through-the-wrapper) | [C++ wrapper](../include/baudtone.hpp) |
| [Python](python.md) | [Load the binding](python.md#load-the-binding) · [Exchange bytes](python.md#transfer-binary-data-in-memory) · [Call Go](python.md#make-a-sip-call-to-go) | [`ctypes` module](../bindings/python/baudtone.py) |
| [Rust](rust.md) | [Cargo setup](rust.md#build-and-link) · [PCM loopback](../bindings/rust/examples/loopback.rs) · [Call Go](rust.md#make-a-sip-call-to-go) | [Rust crate](../bindings/rust/src/lib.rs) |

### API coverage

| Operation | Go | C | C++14 | Python | Rust |
|---|---|---|---|---|---|
| PCM ↔ serial bytes | `Modem` | `bt_create` | `Modem` | `Modem` | `Modem` |
| Raw bits and events | `WriteBits`, `ReadEvents` | `bt_write_bits`, `bt_next_event` | C API via `native_handle()` | `raw_bits=True`, `events()` | `raw_bits: true`, `next_event()` |
| In-band DTMF | `dtmf` | `bt_dtmf_*` | `DTMF` | `DTMF` | `Dtmf` |
| SIP data and RTP digits | `sip.Phone`, `stream.Conn` | `bt_phone_*`, `bt_call_*` | `SIP`, `Call`; C API via `native_handle()` for digits | `SIP`, `Call` | `Phone`, `Call` |
| TIFF fax | `fax` | `bt_fax_*` | `SIP` | `SIP` | `Phone` |
| Custom fax sessions and T.38 packets | `fax.Session`, `fax.Terminal`, `t38` | File helpers only | File helpers only | File helpers only | File helpers only |

## Task guides

| Task | Guide |
|---|---|
| Recover bytes from a recording | [WAV workflow](cli.md#wav-files) |
| Compare modems under noise, delay or drift | [Benchmark](cli.md#reproduce-a-noisy-line) · [Go line simulator](cli.md#simulation-in-go) |
| Test G.726 or G.722 audio | [Line codecs](cli.md#line-codecs) · [Encode and decode packets in Go](go.md#adpcm-packets) |
| Dial, answer or route a SIP call | [Two-terminal example](sip.md#local-data-call) · [Offer routing](sip.md#choose-the-call-type) |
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
- [Test suites and interoperability coverage](verification.md)

For installed Go signatures, run:

```sh
go doc . Modem
go doc ./stream Conn
go doc ./sip Phone
go doc ./fax Session
go doc ./t38 Decoder
```
