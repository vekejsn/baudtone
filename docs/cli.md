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
| `analyze input.wav` | Try all recording profiles and both sender roles |
| `dtmf generate [flags] digits output.wav`, `dtmf detect input.wav` | Generate or detect keypad audio |
| `hayes [flags]` | [Connect a serial client over SIP](hayes.md) |
| `fax send [flags] input.tiff`, `fax receive [flags]` | [Send or receive a Group 3 document](fax.md#cli-reference) |

## Check a modem pair

```sh
build/baudtone loopback --standard auto --codec pcma --link v42bis
build/baudtone loopback --standard auto --peer v22bis
build/baudtone loopback --standard v22bis --link v42bis
build/baudtone loopback --standard v22bis --peer v22
build/baudtone loopback --standard v32 --peer v32-4800
build/baudtone loopback --standard v32 --echo 0.35 --echo-delay 20ms
build/baudtone loopback --standard v32bis --link v42bis
build/baudtone loopback --standard v32bis --peer v32bis-12000
build/baudtone loopback --standard v32bis --peer v32
```

Compare the rate and the `V.8` flag on a clean line:

| Caller and peer | Expected result |
|---|---|
| `auto` and `auto` | `V.8: true`, V.32bis at `14400/14400 bps` |
| `auto` and fixed `v22bis` | `V.8: false`, legacy detection at `2400/2400 bps` |
| `v22bis` and `v22bis` | `2400/2400 bps` |
| `v22bis` and `v22` | `1200/1200 bps` through the V.22bis handshake |
| `v32` and `v32-4800` | `4800/4800 bps` |
| `v32` and `v32` with delayed echo | `9600/9600 bps` |
| `v32bis` and `v32bis`, `v32bis-12000` or `v32` | 14400, 12000 or 9600 bit/s respectively |

With `--link v42bis`, look for `V.42bis TX/RX: true/true` to confirm
compression. The default 256 bytes go **each way**, so a clean transfer
reports `4096 bits, 0 errors`. A payload mismatch produces a nonzero exit
status. With noise, V.32bis may choose a lower rate during training.

For a longer test, send 1 MiB in each direction on one continuous call:

```sh
build/baudtone benchmark --standard v32bis --codec g726-40 --bytes 1048576
```

That's **16,777,216 payload bits** across both directions. Use
[`make soak`](verification.md#long-transfers) to check several codecs,
noisy links and recovery during a transfer.

### Reproduce a noisy line

`benchmark` and `loopback` run the same bidirectional test. For CPU cost
per modem after training, use [BenchmarkTransfer](performance.md#measure-a-transfer).
This example uses A-law, a 14 dB signal-to-noise ratio and a fixed seed:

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
| `--standard` | `v21` | `auto` for [V.8](modem.md#v8-data-calls), or a [fixed profile](modem.md#standards-and-channels) such as `v22bis` or `v32bis-9600` |
| `--peer` | Caller standard | Answerer's standard |
| `--reverse` | Off | Swap the V.23 channels on both modems |
| `--link` | `off` | `v42` requires LAPM; `v42bis` also offers compression |
| `--rate` | `8000` | PCM sample rate in Hz |
| `--bytes` | `256` | Bytes per direction, 1–104,857,600 (100 MiB). Budget about four times this value for the sent and received buffers. |
| `--codec` | `linear` | Linear PCM, `pcma` (A-law), `pcmu` (µ-law) or a [G.726 or G.722 profile](#line-codecs) |
| `--snr` | `0` | Signal-relative noise in dB; zero disables noise |
| `--shift` | `0` | Frequency shift in Hz |
| `--drift` | `0` | Clock drift in parts per million |
| `--delay` | `0` | One-way delay, e.g. `30ms` |
| `--echo` | `0` | Local echo amplitude as a fraction of transmitted PCM |
| `--echo-delay` | `0` | Delay before the local echo returns, e.g. `20ms` |
| `--seed` | `1` | Seed for both payloads and line noise |

The reported bit error rate (BER) compares bytes at the same offset.
Each extra or missing byte adds eight errors. A lost serial frame may
shift the rest of the payload, so a large BER can reflect a framing
problem. With LAPM, compare `bad frames` with the final payload error
count. Random benchmark bytes rarely compress well.

### Line codecs

`loopback` and `benchmark` encode and decode the audio once in each
direction. The suffix selects the codec bit rate in kbit/s. `--rate`
sets the PCM sample rate in Hz. The modems negotiate their own data rate.

| Codec | `--codec` | `--rate` |
|---|---|---|
| G.726 | `g726-16`, `g726-24`, `g726-32` (alias `g726`), `g726-40` | `8000` |
| G.722 | `g722-48`, `g722-56`, `g722-64` (alias `g722`) | `8000` for the lower band, `16000` for both bands |

```sh
build/baudtone loopback --standard v32bis --codec g726-40 --bytes 8192
build/baudtone loopback --standard v32bis-9600 --codec g726-32 --bytes 8192
build/baudtone loopback --standard v22bis --codec g722-64 --rate 16000
```

In the first test, V.32bis carried 131072 bits at 14400 bit/s without
errors. Changing only the codec to `g726-32` produced errors at 12000
bit/s. The second command caps the modem at 9600 bit/s and passed with
the same payload. V.32 and V.32bis require 8 kHz, so the wideband
example uses V.22bis.

In Go, set `simulation.Config.Codec` to `simulation.G726_40`,
`simulation.G722_64` or another [profile](../simulation/codec.go).
`simulation.ParseCodec` accepts the CLI names. At 16 kHz, the G.722
path buffers one sample to form pairs in addition to the filter delay.
For SIP calls, see [codec negotiation](sip.md#codec-negotiation).

## WAV files

`encode`, `decode` and `analyze` support `v21`, `v23`, `bell103`, `v22`,
`bell212a` and `v22bis`. V.8 (`auto`), V.32 and V.32bis require live
two-way audio at 8000 Hz.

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

Create a line with `line, err := simulation.NewLine(cfg)` and check `err`.
For manual clocks call `line.Process(a, b)` with distinct, equal-length
PCM buffers. Before the call, each holds the named endpoint's outgoing
audio. Afterward, `a` holds the input for A and `b` the input for B.
Don't swap them a second time.
