# CLI and line simulation

[Documentation](README.md) / Tools / Command line

Run commands from the repository root. Go 1.23 or later builds the CLI
without a C compiler:

```sh
CGO_ENABLED=0 go build -o build/baudtone ./cmd/baudtone
build/baudtone standards
```

`make cli` builds the same executable with your Go environment defaults.
The `standards` command lists [data modem profiles](modem.md#standards-and-channels),
including the transmit rate for each role. Put options before positional
arguments. A nonzero exit status indicates an error.

| Command | Purpose |
|---|---|
| `standards` | List data standards and nominal rates |
| `loopback [flags]`, `benchmark [flags]` | Exchange seeded payloads across a simulated line |
| `encode [flags] input.bin output.wav` | Record one transmitter |
| `decode [flags] input.wav [output.bin]` | Recover bytes, writing to stdout if no output path is given |
| `analyze input.wav` | Try all standard and sender-role combinations |
| `dtmf generate [flags] digits output.wav`, `dtmf detect input.wav` | Generate or detect keypad audio |
| `hayes [flags]` | [Connect a serial client over SIP](hayes.md) |
| `fax send [flags] input.tiff`, `fax receive [flags]` | [Send or receive a Group 3 document](fax.md#cli-reference) |

## Check a modem pair

```sh
build/baudtone loopback --standard v22bis --link v42bis
build/baudtone loopback --standard v22bis --peer v22
```

The first command should report `2400/2400 bps`, `4096 bits, 0 errors`
and `V.42bis TX/RX: true/true`. The second shows fallback to
`1200/1200 bps`. The default 256 bytes go **each way**, so the total
is 256 × 2 × 8 bits. A payload mismatch produces a nonzero exit status.

### Reproduce a noisy line

`benchmark` and `loopback` run the same bidirectional test. This example
uses A-law, a 14 dB signal-to-noise ratio and a fixed seed:

```sh
build/baudtone benchmark --standard v22bis --link v42bis \
  --codec pcma --snr 14 --shift 2 --drift 80 --delay 30ms \
  --bytes 8192 --seed 1
```

On the reference run, LAPM detected 3 bad frames and made 6
retransmissions. The final payload had 0 errors across 131072 bits.
`simulated` measures audio time; `elapsed` measures execution time.
Keep the seed fixed and vary one impairment to compare runs.

| Option | Default | Meaning |
|---|---|---|
| `--standard` | `v21` | `v21`, `v23`, `bell103`, `v22`, `bell212a` or `v22bis` |
| `--peer` | Caller standard | Answerer's standard |
| `--reverse` | Off | Swap the V.23 channels on both modems |
| `--link` | `off` | `v42` requires LAPM; `v42bis` also offers compression |
| `--rate` | `8000` | PCM sample rate in Hz |
| `--bytes` | `256` | Bytes per direction, 1–1,048,576 |
| `--codec` | `linear` | Linear PCM, `pcma` (A-law) or `pcmu` (µ-law) |
| `--snr` | `0` | Signal-relative noise in dB; zero disables noise |
| `--shift` | `0` | Frequency shift in Hz |
| `--drift` | `0` | Clock drift in parts per million |
| `--delay` | `0` | One-way delay, e.g. `30ms` |
| `--seed` | `1` | Seed for both payloads and line noise |

The reported bit error rate (BER) compares bytes at the same offset.
Each extra or missing byte adds eight errors. A lost serial frame may
shift the rest of the payload, so a large BER can reflect a framing
problem. With LAPM, compare `bad frames` with the final payload error
count. Random benchmark bytes rarely compress well.

## WAV files

Use fresh filenames. The CLI creates new outputs and refuses to replace
existing files. This example records the 1200 bit/s answer channel of V.23:

```sh
work=$(mktemp -d)
printf 'Hello, modem!\n' > "$work/input.bin"
build/baudtone encode --standard v23 --role answer \
  "$work/input.bin" "$work/call.wav"
build/baudtone analyze "$work/call.wav"
build/baudtone decode --standard v23 --role answer \
  "$work/call.wav" "$work/recovered.bin"
cmp "$work/input.bin" "$work/recovered.bin"
```

Look for `v23` with `sender=answer`, `bytes=14` and `framing_errors=0`.
`cmp` exits silently when the files match. `analyze` tries candidate
decoders; it can't distinguish every standard. V.22 and Bell 212A share
a data waveform.

- **Role:** `--role` names the **transmitter** for both commands. Use
  `originate` (default) or `answer`. Match `--reverse` for reversed V.23.
- **Audio:** mono signed 16-bit PCM WAV. Set `--rate` on encode. Decode
  takes the rate from the WAV header and stops at the first carrier loss.
- **Framing:** the CLI uses 8N1. For a different serial format or raw
  bits, use a [modem instance](go.md#adapt-the-loop-to-live-audio).
- **Training:** recordings bypass the interactive handshake. V.22bis
  encode uses a 350 ms 1200 bit/s pilot, scrambled 2400 bit/s marks and
  then data. Its decoder assumes this 2400 bit/s recording format.

## Keypad audio

```sh
work=$(mktemp -d)
build/baudtone dtmf generate --tone 80ms --gap 60ms '55*#ABCD' "$work/keys.wav"
build/baudtone dtmf detect "$work/keys.wav"
```

The detector prints `55*#ABCD`. Quote the digits to protect `*` and `#`
from the shell. Generation defaults to `--rate 8000`, `--tone 100ms`,
`--gap 70ms` and `--level -10` dBm0 **per tone**. Each digit has two
tones. The queue holds 256 keys from `0`–`9`, `*`, `#`, `A`–`D`.
See [DTMF on live calls](sip.md#keypad-signaling) for RTP events.

## Simulation in Go

Run `go run ./examples/simulate` and open
[`examples/simulate/main.go`](../examples/simulate/main.go). The
[`simulation.Call`](../simulation/call.go) runner borrows two fresh,
idle byte-mode modems with opposite roles and a line at the same sample
rate. It starts `Payload` and `Reply` concurrently once both carriers lock.
Compare `ReceivedByAnswerer` with `Payload` and `ReceivedByOriginator`
with `Reply`. A nil error alone doesn't guarantee matching bytes.

`Call.Timeout` defaults to 30 seconds of simulated time. With 8N1,
allow ten bit periods per character on the slower channel, plus training
and delay. For example, 300 bytes on V.23's 75 bit/s channel need at
least 40 seconds. Increase `Timeout` accordingly. The context controls
wall-clock cancellation; partial results survive errors.

[`simulation.Config`](../simulation/line.go) also supports `AttenuationDB`,
`EchoGain`, `EchoDelay`, a `BandLimit` approximation of 300–3400 Hz,
`PacketLoss` (probability per 20 ms packet), `Jitter` and timed
`Interruptions`. Packets later than the `Delay` playout deadline drop.
Negative clock drift adds 100 ms of buffering and frequency shifting adds
filter delay. Recreate the line with the same seed to replay a run.

For manual clocks call `line.Process(a, b)` with distinct, equal-length
PCM buffers. Before the call, each holds the named endpoint's outgoing
audio. Afterward, `a` holds the input for A and `b` the input for B.
Don't swap them a second time.
