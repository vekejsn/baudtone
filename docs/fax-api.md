# Integrating Group 3 fax

[Documentation](README.md) · [CLI walkthrough](fax.md) · [TIFF limits](fax.md#document-requirements)

Use the file helpers when your application has a TIFF path. Use a
`fax.Session` when you need the pixels in memory, call routing, negotiated
rates or your own media transport.

| Your application supplies | G.711 / audio | T.38 |
|---|---|---|
| SIP endpoint and file paths | `fax.Send`, `fax.Receive` | `fax.SendT38`, `fax.ReceiveT38` |
| Already established call | `session.Run(ctx, audio)` | `session.RunT38(ctx, transport)` |
| Media clock and buffers | `session.Transmit`, `session.Receive` | `terminal.Tick`, `terminal.ReceiveIFP` |

## Go: send a file

Start the [G.711 receiver](fax.md#2-start-the-receiver), save this as
`send.go` outside the repository and run `go run /path/to/send.go` from the
repository root. The input path is relative to the working directory.

```go
package main

import (
    "context"
    "log"
    "time"

    "baudtone/fax"
    "baudtone/sip"
)

func send() error {
    phone, err := sip.New(sip.Config{BindHost: "127.0.0.1"})
    if err != nil {
        return err
    }
    defer phone.Close()

    ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
    defer cancel()
    return fax.Send(ctx, phone, "sip:fax@127.0.0.1:15070", "document.tiff")
}

func main() {
    if err := send(); err != nil {
        log.Fatal(err)
    }
}
```

For the [direct T.38 receiver](fax.md#4-try-direct-t38), change the call to
`fax.SendT38` and use port `15071`. To receive a file instead, set
`BindPort` on the phone and call `fax.Receive(ctx, phone, "new.tiff")` or
`fax.ReceiveT38(ctx, phone, "new.tiff")`. Each function handles one call.
The phone can be reused. The file helpers take a **filename**; directory
output with automatic naming is a CLI feature.

### Compatibility options

The zero value of `fax.Config` enables all supported fax modes. Its methods
have the same arguments as the package functions. For example, use
`cfg := fax.Config{DisableV17: true}` followed by `cfg.Send(ctx, phone, uri, path)`
to try V.29 and V.27ter without disabling error correction.

| `fax.Config` field | CLI equivalent | Effect |
|---|---|---|
| `MaxBitRate` | `--max-rate` | Limits the rate. Receivers advertise whole modem families. |
| `DisableV17` | `--no-v17` | Excludes V.17, including its 7200 and 9600 bps modes. |
| `OneDimensional` | `--mh` | Restricts image coding to T.4 Modified Huffman. |
| `DisableECM` | `--no-ecm` | Disables error correction and T.6 MMR. T.4 MR remains available. |

## Go: route incoming calls

For a dedicated fax endpoint that accepts either transport, use
`WaitRing` to inspect the **initial** offer before answering. This function
returns the confirmed pages in memory. An audio offer alone cannot tell
you whether the caller is a fax machine: on a shared endpoint, route by
`ring.Recipient()` or another application rule first.

```go
func receiveOne(ctx context.Context, phone *sip.Phone) ([]fax.Page, error) {
    ring, err := phone.WaitRing(ctx)
    if err != nil {
        return nil, err
    }
    session := fax.NewReceiver()
    if ring.OffersT38() {
        media, err := ring.AnswerT38(ctx)
        if err != nil {
            return nil, err
        }
        if err := session.RunT38(ctx, media); err != nil {
            return nil, err
        }
    } else {
        audio, err := ring.AnswerAudio(ctx)
        if err != nil {
            return nil, err
        }
        if err := session.Run(ctx, audio); err != nil {
            return nil, err
        }
    }
    return session.Pages(), nil
}
```

Answer or reject each `Incoming` once. The runners own and close the
accepted media. On success, use `fax.WriteTIFF(path, pages)` to create a
new file, or process the pages directly. If you need the path reserved
before answering, use a file helper instead.

## Pages and diagnostics

`fax.ReadTIFF` returns `[]fax.Page`. `fax.FromImage` converts a square-pixel
Go image to a fine-resolution page. The [test document generator](../examples/fax/main.go)
shows both image conversion and multipage output.

Each row has `fax.Width` (1728) pixels in `fax.Stride` (216) bytes, left to
right, most significant bit first. One means black. For example, to draw
one black pixel at `(x, y)` in a blank fine-resolution page:

```go
p := fax.Page{Pixels: make([]byte, 120*fax.Stride), Fine: true}
x, y := 100, 25
p.Pixels[y*fax.Stride+x/8] |= 0x80 >> (x % 8)
```

Pass `[]fax.Page{p}` to `fax.NewSender`. Keep the page slice and its pixel
buffers unchanged until the call finishes. Create one session per call
and serialize access. When a runner owns the session, inspect it after
the runner returns. Check its return value for context, transport and fax
protocol errors. The file helpers can also report filesystem errors.

| `session.Stats()` field | How to read it |
|---|---|
| `BitRate`, `Modulation` | Zero rate means negotiation has not selected a mode. Compare `Modulation` with `fax.V17`, `fax.V29` or `fax.V27ter`. |
| `Encoding`, `ECM` | The current image coding (`fax.MH`, `fax.MR`, `fax.MMR`) and whether error correction was negotiated. |
| `Pages` | Number of confirmed pages, not the number supplied to the sender. |
| `Retries` | Retry attempts, including control retries, training fallback and ECM rounds. |
| `RetransmittedFrames` | Individual ECM image frames this sender sent again. This excludes UDPTL redundancy. |

On a manually driven session, stop when `Done()` is true and check `Err()`.
`Pages()` returns only confirmed received pages, even if a later page failed.
It returns `nil` on a sender. Use `errors.Is` for `fax.ErrDocument`,
`fax.ErrTimeout`, `fax.ErrTraining`, `fax.ErrProtocol`, `fax.ErrPage`,
`context.Canceled` and `context.DeadlineExceeded`. A context deadline limits
the overall call; a fax timeout is a protocol timer.

## Custom media loops

### PCM

`session.Run` expects a paced `baudtone.Audio` provider, signed mono
8 kHz PCM and full 160-sample reads and writes. The reader and writer
run concurrently. `Close` must release both operations.

If you supply the clock instead, the block size is arbitrary. Here is the
inner loop for a pair of sessions, `tx` and `rx`, connected in memory:

```go
var forward, reverse [160]int16
for !tx.Done() || !rx.Done() {
    tx.Transmit(forward[:])
    rx.Transmit(reverse[:])
    rx.Receive(forward[:])
    tx.Receive(reverse[:])
    if tx.Err() != nil || rx.Err() != nil {
        break
    }
}
```

Both `Transmit` calls are necessary: they advance protocol timers and
provide the reverse channel for acknowledgments. For a simulated telephone
line, insert `line.Process(forward[:], reverse[:])` after both transmissions.
It **swaps the directions in place**, so then feed `forward` to `tx.Receive`
and `reverse` to `rx.Receive`. See the [impaired-line test](../fax/session_test.go).

### T.38

Use `session.RunT38` for a `t38.Transport` with one complete UDPTL datagram
per read or write. Support one concurrent reader and writer, and make
`Close` unblock both so cancellation can finish. For an application that
already owns the clock, call
`term, err := session.T38(version)` on a fresh session. Check the error
before using the terminal. Choose the negotiated IFP version (`0` or `1`).

1. Call `term.Tick()` once per 20 ms, even while listening. A nil result
   means silence on the packet interface. Send or copy any nonempty IFP
   before the next tick.
2. For raw UDPTL, wrap each outgoing IFP with `encoder.Encode(ifp)` and
   send the returned datagram before reusing the encoder. Set `encoder.MaxSize`
   to the peer's negotiated datagram limit.
3. Give each incoming datagram to `decoder.Decode`. Its callback receives
   ordered, deduplicated IFP messages and a count of unrecovered messages
   immediately before each one. Pass both to `term.ReceiveIFP(ifp, gap)`.
   Check for errors from both layers.
4. Keep one encoder and decoder per call. If the application already
   transports ordered IFP messages, omit UDPTL framing and supply the
   gap count directly. Do not mix PCM and IFP on the same session.

The [packet-loss example](../fax/terminal_test.go) demonstrates redundancy
and ECM recovery. The [real-time runner](../fax/relay_call.go) shows how
to coordinate the timer, a blocking reader and cancellation.

For packet-level access, `transport.Parameters()` returns the negotiated
IFP version, datagram size limit and maximum fax rate. Use `t38.Parse`
on the IFP message inside the decoder callback, not on the full datagram.
`packet.Count == 0` identifies an indicator. Otherwise, inspect
`packet.Fields[:packet.Count]` and copy any data you keep before reusing
the input buffer. `t38.ErrPacket` signals an invalid or unsupported packet.
Use `t38.AppendIndicator` or `t38.AppendData` to construct an IFP message
before wrapping it with `encoder.Encode`.

## Rust

Use [`Phone::send_fax` and `Phone::receive_fax`](rust.md#fax-files)
with `FaxTransport::G711` or `FaxTransport::T38`. Cargo links the native
archive automatically.

## Python, C and C++

Build the [native library](c.md#build-and-link) with `make shared`.
These APIs use the default fax negotiation settings. Calls block until
completion or failure; timeouts are in milliseconds. Use a new destination
filename for each receive.

### Python

With the direct T.38 receiver running on port `15071`, save this as
`send.py` and run `PYTHONPATH="$PWD/bindings/python" python3 send.py`
from the repository root:

```python
import baudtone as bt

with bt.SIP() as phone:
    phone.send_fax("sip:fax@127.0.0.1:15071", "document.tiff",
                   timeout_ms=120000, t38=True)
```

To answer, use `with bt.SIP(port=15071) as phone:` and call
`phone.receive_fax("new.tiff", timeout_ms=120000, t38=True)`.
Omit `t38=True` for G.711. Failures raise `OSError`.

### C

```c
#include "baudtone.h"

int main(void) {
    bt_handle_t phone;
    int rc = bt_phone_create("127.0.0.1", 0, "", "", 0, &phone);
    if (rc != BT_OK) return 1;
    rc = bt_fax_send_t38(phone, "sip:fax@127.0.0.1:15071",
                         "document.tiff", 120000);
    bt_destroy(phone);
    return rc == BT_OK ? 0 : 1;
}
```

To answer, bind a fixed port and call `bt_fax_receive_t38(phone, path, timeout_ms)`.
For G.711 use `bt_fax_send` or `bt_fax_receive`. All return `BT_OK` on
success or a negative [ABI status](../include/baudtone.h) on failure.
Release the phone handle once, after the last call.

### C++14

```cpp
#include "baudtone.hpp"
#include <iostream>

int main() {
    try {
        baudtone::SIP phone("127.0.0.1", 15071);
        phone.receive_fax_t38("new.tiff", 120000);
    } catch (const std::runtime_error& e) {
        std::cerr << e.what() << '\n';
        return 1;
    }
}
```

Use `phone.send_fax_t38(uri, path, timeout_ms)` to send. For G.711 use
`send_fax` and `receive_fax`. The wrapper releases the phone on scope exit.

On Linux, save the two native examples as `send.c` and `receive.cpp` and
build them from the repository root:

```sh
cc -std=c11 -Iinclude send.c -Lbuild -lbaudtone -Wl,-rpath,"$PWD/build" -o build/fax-send
c++ -std=c++14 -Iinclude receive.cpp -Lbuild -lbaudtone -Wl,-rpath,"$PWD/build" -o build/fax-receive
```

Start `build/fax-receive` before `build/fax-send`. These two programs use
the same port as the CLI T.38 example, so run one receiver at a time.
