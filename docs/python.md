# Python guide

[Documentation](README.md) / Languages / Python

[`baudtone.py`](../bindings/python/baudtone.py) loads the native
library with `ctypes`. It uses the Python standard library. Run the
commands below from the repository root with Python 3, Go 1.23+ and
a working C compiler for CGO.

## Load the binding

```sh
make shared
export PYTHONPATH="$PWD/bindings/python${PYTHONPATH:+:$PYTHONPATH}"
python3 -c 'import baudtone as bt; print(bt.__file__)'
```

The path should end in `bindings/python/baudtone.py`. The module
loads `BAUDTONE_LIB` if set. Otherwise it looks in the checkout's
`build/` directory before using the platform loader. To use a separate
Linux build, set `export BAUDTONE_LIB=/absolute/path/libbaudtone.so`
**before** importing the module. On macOS use `libbaudtone.dylib`;
on Windows use [baudtone.dll](c.md#build-and-link).

## Transfer binary data in memory

Run this in Python after setting `PYTHONPATH`. The `with` blocks release
both native handles even if a call raises an exception.

```python
import baudtone as bt

message = b"\x00A\xff"
with bt.Modem(bt.V22BIS, link=bt.V42BIS) as caller, \
     bt.Modem(bt.V22BIS, bt.ANSWER, link=bt.V42BIS) as answer:
    if caller.write(message) != len(message):
        raise IOError("short write")
    received = bytearray()
    for _ in range(500):
        forward = caller.transmit(160)
        reverse = answer.transmit(160)
        answer.receive(forward)
        caller.receive(reverse)
        received.extend(answer.read())
        if len(received) >= len(message):
            break
    if received != message:
        raise IOError(f"unexpected message: {received!r}")
    print(received.hex(), "at", answer.rx_bit_rate, "bps")
```

Expected output: `0041ff at 2400 bps`. This advances up to ten seconds of
audio without waiting for wall time. Both directions must run during
training and while the link acknowledges frames.

### Choose the data format

`Modem` defaults to V.21, originate, 8000 Hz, 8N1, full duplex and no
link layer. See [configuration by language](modem.md#configuration-by-language)
for the optional keyword arguments.

| Task | Constructor or setting |
|---|---|
| V.23 with fast caller | `bt.Modem(bt.V23, reverse_channels=True)` and the same option on the answerer |
| Seven-bit text with even parity | `bt.Modem(bt.V21, serial="7E1")` |
| Unframed data | `bt.Modem(bt.BELL103, raw_bits=True)`; write `bytes([1, 0, 1])`, one byte per bit |
| One-way V.22 recording | `bt.Modem(bt.V22, simplex=True)`; keep the mark lead |
| LAPM without compression | `bt.Modem(bt.V22BIS, link=bt.V42)` |
| Cap Auto at 2400 bit/s and extend the carrier-loss timer | `bt.Modem(bt.AUTO, link=bt.V42BIS, max_rate=2400, carrier_loss_ms=250)` |

`transmit(count)` returns an `array('h')` of signed native-endian samples.
`receive(pcm)` accepts that array or an iterable of sample values. Decode
packed audio bytes into signed samples first. Passing `bytes` directly
would treat each byte as a separate sample.

`write(data)` returns the accepted byte count. Keep the remaining
suffix after a short write. A full queue with no progress raises
`OSError` with `errno == -5`; advance audio before retrying.
`Modem.read(size=8192)` returns immediately with `b""` if empty.
Use `modem.send_break(250)` for a 250 ms BREAK in ordinary serial mode.

## Make a SIP call to Go

In another terminal, run `go run ./examples/sip answer` from the checkout.
Wait for `Waiting on 127.0.0.1:15060`. In the shell where you set
`PYTHONPATH`, run:

```sh
python3 examples/python/call.py
```

The [Python caller](../examples/python/call.py) receives `PING` at
2400 bit/s and returns `PONG`. It uses `bt.AUTO` with `max_rate=2400`.
Run the answerer with `answer -v8` to try V.8 instead of legacy detection.
The [Go endpoint](../examples/sip/main.go)
prints `Received PONG at 2400 bps` and exits after hangup.

To reverse the roles, start this Python answerer first, then run
`go run ./examples/sip dial` in a second terminal:

```python
import baudtone as bt

with bt.SIP(port=15060, jitter_ms=100) as phone:
    with phone.accept(bt.AUTO, link=bt.V42BIS, timeout_ms=60000,
                      max_rate=2400, carrier_loss_ms=250) as call:
        call.deadline(10000)
        if call.write(b"PING") != 4:
            raise IOError("short write")
        call.drain(5000)
        reply = bytearray()
        while len(reply) < 4:
            chunk = call.read(4 - len(reply))
            if not chunk:
                raise EOFError("incomplete reply")
            reply.extend(chunk)
        print(bytes(reply))
        # Keep receiving until the caller finishes its own drain and hangs up.
        try:
            call.read(1)
        except OSError as exc:
            if exc.errno not in (-2, -3, -7):
                raise
```

Calls and registrations keep their `SIP` phone alive until they close.
If you close the phone explicitly or leave its `with` block, its calls and
registration end too.

`SIP.dial` defaults to 30 seconds; `SIP.accept` defaults to an indefinite
wait. `Call.read` **blocks** and may return fewer bytes than requested.
`deadline(ms)` sets a single deadline relative to now for subsequent
reads and writes. Reset it for a new operation or clear it with `0`.
`drain(ms)` has its own timeout. See [SIP delivery](sip.md#deadlines-and-delivery).

For a PBX, nest `with phone.register(uri, expiry_s=3600, keepalive_s=30) as reg:`
inside the phone context. Check `reg.done` for early termination. Exiting
the context removes the contact and reports any registration error.
See [media options and statistics](sip.md#rtp-timing-and-statistics).

## DTMF and fax

For in-band keypad audio use a streaming `DTMF` object:

```python
import baudtone as bt

with bt.DTMF(tone_ms=80, gap_ms=60) as tones:
    tones.queue("55*#")
    digits = []
    while True:
        block = tones.generate(160)
        if not block:
            break
        digits.append(tones.detect(block))
    print("".join(digits))
```

Expected output: `55*#`. On a connected SIP modem call,
`call.send_dtmf("55#", timeout_ms=2000)` and `call.read_dtmf(timeout_ms=2000)`
use RTP events instead of mixing tones into modem audio. Each read
returns one character.

For documents call `phone.send_fax(uri, path)` or `phone.receive_fax(path)`.
Both accept `timeout_ms` and the keyword `t38=True` for direct T.38.
See the [Python fax example](fax-api.md#python).

## Inspect a failed transfer

Read `modem.stats.framing_errors`, `modem.stats.overflows` and
`modem.stats.signal_level_dbm0` while the object is open. Iterating
`modem.events()` consumes pending events. The [C header](../include/baudtone.h)
defines the numeric event types. Both `Modem` and `Call` expose
`tx_bit_rate`, `rx_bit_rate` and `link_stats`, including `bad_frames`
and `retransmissions`.

| Exception | What to check |
|---|---|
| `ModuleNotFoundError` | Set `PYTHONPATH` in the same shell or environment as the interpreter. |
| `OSError` at import | Check the library filename, CPU architecture and loader dependencies. |
| `ImportError` about ABI or a missing symbol | Rebuild the library from the same checkout and check `BAUDTONE_LIB`. |
| `TypeError` or `ValueError` during setup | Check option spelling, serial format and numeric ranges. |
| `OSError` during a call | Match `exc.errno` to the [negative ABI status codes](c.md#handles-and-return-values). |

After a local modem hangup, use `modem.reset()` to reuse its settings.
For SIP, open another call on the phone.
