# Go guide

[Documentation](README.md) / Languages / Go

Use `baudtone` directly when your application owns the audio clock.
For SIP, start with a [single call](sip.md#local-data-call) or a
[concurrent listener](sip.md#listen-for-concurrent-calls-in-go). Both
give you a byte stream and handle the audio for you.

## Import a local checkout

Go 1.23 or later can build the core without CGO. The checkout declares
`module baudtone`. In a **separate** project, point a local `replace`
at the directory containing this repository's `go.mod`:

```sh
# Start in the BaudTone repository.
modem_dir="$PWD"
mkdir ../modem-demo
cd ../modem-demo
go mod init example.com/modem-demo
go mod edit -require=baudtone@v0.0.0
go mod edit -replace="baudtone=$modem_dir"
```

In an existing module, run just the two `go mod edit` commands with
`modem_dir` set to the absolute checkout path. The local replacement
supplies the source for the placeholder version `v0.0.0`.

## Exchange bytes over PCM

Save this program as `main.go` in `modem-demo`. It connects two V.22bis
modems in memory. Each iteration moves 160 samples in each direction,
equivalent to 20 ms at 8 kHz. The reverse channel carries training and
acknowledgments even though only the caller sends application bytes.

```go
package main

import (
    "bytes"
    "fmt"
    "log"

    bt "baudtone"
)

func run() error {
    cfg := bt.Config{Standard: bt.V22bis, Link: bt.V42bis}
    caller, err := bt.New(cfg)
    if err != nil {
        return err
    }
    defer caller.Close()
    cfg.Role = bt.Answer
    answer, err := bt.New(cfg)
    if err != nil {
        return err
    }
    defer answer.Close()

    payload := []byte{0x00, 0x41, 0xff}
    if _, err := caller.Write(payload); err != nil {
        return err
    }
    var forward, reverse [160]int16
    var got [3]byte
    used := 0
    for range 500 { // 10 seconds of simulated audio
        if err := caller.Transmit(forward[:]); err != nil {
            return err
        }
        if err := answer.Transmit(reverse[:]); err != nil {
            return err
        }
        if err := answer.Receive(forward[:]); err != nil {
            return err
        }
        if err := caller.Receive(reverse[:]); err != nil {
            return err
        }
        n, err := answer.ReadAvailable(got[used:])
        if err != nil {
            return err
        }
        used += n
        if used == len(got) && caller.TxIdle() {
            if !bytes.Equal(got[:], payload) {
                return fmt.Errorf("unexpected bytes: %x", got)
            }
            fmt.Printf("%x at %d bps\n", got, answer.Stats().RxBitRate)
            return nil
        }
    }
    return fmt.Errorf("transfer timed out after %d bytes", used)
}

func main() {
    if err := run(); err != nil {
        log.Fatal(err)
    }
}
```

```sh
go mod tidy
CGO_ENABLED=0 go run .
```

Expected output: `0041ff at 2400 bps`. To test fallback, set
`cfg.Standard = bt.V22` just before creating `answer`. The bytes stay the
same and the rate drops to 1200 bit/s.

## Adapt the loop to live audio

Use one modem per endpoint. Feed the microphone or network input to
`Receive` and send the buffer filled by `Transmit` to the output. Both
take `[]int16` linear mono PCM at the modem's configured sample rate.
Reuse buffers in the audio callback. The modem accepts arbitrary block
lengths; it doesn't sleep or open an audio device.

For a long message, keep the unsent suffix across callbacks. This helper
makes **one** write attempt per tick. It returns the bytes still pending:

```go
func enqueue(m bt.Modem, pending []byte) ([]byte, error) {
    n, err := m.Write(pending)
    if err == bt.ErrFull {
        err = nil // The next Transmit call will make progress.
    }
    return pending[n:], err
}
```

Never retry a full queue in a tight loop on the audio thread. Continue
to clock the modem and read `dst[:n]` after `ReadAvailable(dst)`.
An empty queue returns `(0, nil)`. After carrier loss you can still
read buffered bytes until the modem returns `bt.ErrDisconnected`.

### Use a blocking stream

If your device implements [`bt.Audio`](../config.go), adapt the modem to
[`net.Conn`](../stream/conn.go). Import `context` and `baudtone/stream`.
The following function takes ownership of a fresh byte-mode modem and
its audio provider:

```go
func connect(lifetime, setup context.Context, m bt.Modem, audio bt.Audio) (*stream.Conn, error) {
    conn := stream.New(m, audio)
    go conn.Run(lifetime)
    if err := conn.WaitCarrier(setup); err != nil {
        conn.Close()
        return nil, err
    }
    return conn, nil
}
```

Keep `lifetime` active until hangup. Limit carrier acquisition separately
with `setup`. The provider must match `m.Config().SampleRate`, pace
concurrent reads and writes in `SampleRate/50` sample blocks, and complete
each block or return an error. `Close` must release pending I/O.

Call `conn.SetDeadline` for stream I/O, `conn.Drain(ctx)` after the last
write and `conn.Close()` to release both resources. See
[stream completion](sip.md#deadlines-and-delivery) for what `Drain` guarantees.

## WAV files and G.711 samples

Use `baudtone/wav` for mono signed 16-bit PCM. Open an `io.Reader` with
`r, err := wav.NewReader(src)` and match the modem's `SampleRate` to
`r.SampleRate`. Pass only the first `n` samples from `r.ReadPCM(buf)`
to `m.Receive`. A normal end returns `io.EOF`; `wav.ErrFormat` indicates
an unsupported format. See [recording profiles](cli.md#wav-files) for
the role and training settings.

For output, `wav.NewWriter(dst, rate)` needs an `io.WriteSeeker` so
`Close` can update the RIFF lengths. Call `WritePCM` for each block,
check the writer's `Close` error, then close the underlying file yourself.

For a G.711 payload, `baudtone/codec/g711` converts one sample at a time:
`EncodeA` and `DecodeA` for PCMA, `EncodeMu` and `DecodeMu` for PCMU.
Each payload byte represents one PCM sample. A 20 ms packet at 8 kHz
therefore holds 160 bytes before RTP headers. A SIP modem call already
performs this conversion.

## ADPCM packets

[`baudtone/codec/g726`](../codec/g726/g726.go) accepts 8 kHz mono PCM.
[`baudtone/codec/g722`](../codec/g722/g722.go) uses 16 kHz for its
wideband packet API. Both use `[]int16` and take bit rates in bit/s.
Keep one encoder and one decoder per direction across successive packets.
Creating new ones resets the predictors.

| Package | Bit rates | Samples per 20 ms | Bytes per 20 ms |
|---|---|---:|---|
| `g726` | 16000, 24000, 32000, 40000 | 160 | 40, 60, 80, 100 |
| `g722` | 48000, 56000, 64000 | 320 | 120, 140, 160 |

For example, after importing `baudtone/codec/g726`, use this inside
a function returning `error` with `blocks` containing 160 samples each:

```go
enc, err := g726.NewEncoder(40000)
if err != nil {
    return err
}
dec, err := g726.NewDecoder(40000)
if err != nil {
    return err
}
packet := make([]byte, 0, 100)
pcm := make([]int16, 0, 160)
for _, block := range blocks {
    packet, err = enc.Encode(packet[:0], block)
    if err != nil {
        return err
    }
    pcm, err = dec.Decode(pcm[:0], packet)
    if err != nil {
        return err
    }
    // Consume pcm before the next iteration reuses its buffer.
}
```

Both methods append to the destination. Packets must end on both a
codeword and a byte boundary. Incomplete input returns an error before
the codec advances. G.726 defaults to RFC 3551 packing, least significant
bits first. Set `enc.AAL2` and `dec.AAL2` to `true` for most significant
bits first. G.722 packs 6- and 7-bit words low bits first and stores each
8-bit word in one byte.

For unpacked codewords, G.726 has `EncodeSample` and `DecodeSample`.
G.722 has `EncodePair` and `DecodePair` for 16 kHz PCM. Use `EncodeLow`
and `DecodeLow` for one 8 kHz sample per word with no upper-band audio.

## Handle modem errors

| Error | Action |
|---|---|
| `bt.ErrConfig` | Check the [settings and limits](modem.md#defaults-and-limits), including combinations such as raw mode with V.42. |
| `bt.ErrMode` | For PCM, match byte or bit operations to `RawBits`. During V.8 setup, check the common modem families and LAPM requirement. For SIP, check the offered media and codecs. |
| `bt.ErrFull` | Retain only the unaccepted suffix and advance the transmit clock. |
| `bt.ErrTimeout` | Check training events and the receive clock. Reset before trying again. |
| `bt.ErrDisconnected` | Finish reading queued data, then reset or close. |
| `bt.ErrClosed` | Create a new modem. A closed instance can't reset. |

Use `go doc baudtone.Modem` for method signatures. For line noise and
delay, start with [simulation.Run](cli.md#simulation-in-go). For TIFF
documents use the [fax API](fax-api.md) instead of a byte-mode modem.
