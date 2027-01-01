# Rust guide

[Documentation](README.md) / Languages / Rust

The [crate](../bindings/rust/) wraps the [C ABI](../include/baudtone.h)
and has no third-party Rust dependencies. It uses the same Go modem, SIP
and fax implementations as the other bindings.

## Build and link

Install Rust and Cargo 1.72+, Go 1.23+ and a C compiler. From the repository
root, run the [PCM loopback](../bindings/rust/examples/loopback.rs):

```sh
cargo run --manifest-path bindings/rust/Cargo.toml --example loopback
```

Expected output: `0041ff at 2400 bps`. The example connects two Auto
modems in memory. The answerer caps negotiation at 2400 bit/s, and
the example checks V.42bis and all three bytes.

To use the crate from a neighboring Cargo project, add this to its
`Cargo.toml`, adjusting the path to your checkout:

```toml
[dependencies]
baudtone = { path = "../baudtone/bindings/rust" }
```

Cargo builds a native archive under its own target directory and links it
into the executable. No shared library search path is needed. To reuse a
prebuilt ABI v1 archive instead, set `BAUDTONE_LIB_DIR` to the directory
containing `libbaudtone.a`. The archive must match the Rust target.

```sh
make static
BAUDTONE_LIB_DIR="$PWD/build" cargo run --manifest-path bindings/rust/Cargo.toml --example loopback
```

Run `make check-rust` for integration tests or
`cargo doc --manifest-path bindings/rust/Cargo.toml --no-deps --open`
for the API reference.

## Configure a PCM modem

`Config::default()` selects a V.21 caller and 8 kHz, 8N1 operation. Set
`role: Role::Answer` for the other end. This example sends a one-way
V.23 recording:

```rust
use baudtone::{Config, Modem, Role, Standard};

fn main() -> baudtone::Result<()> {
    let cfg = Config { standard: Standard::V23, ..Config::default() };
    let tx = Modem::simplex(Config { role: Role::Answer, ..cfg })?;
    let rx = Modem::simplex(cfg)?;
    let mut pcm = [0i16; 8000];
    let mut data = [0u8; 3];
    assert_eq!(tx.write(&[0x00, 0x41, 0xff])?, 3);
    tx.transmit(&mut pcm)?;
    rx.receive(&pcm)?;
    assert_eq!(rx.read(&mut data)?, 3);
    assert_eq!(data, [0x00, 0x41, 0xff]);
    Ok(())
}
```

For a two-way call use `Modem::new` and clock both directions continuously,
including silence. `transmit` fills a `&mut [i16]`; `receive` consumes a
`&[i16]`. The slices are borrowed only during each call.

- `write` returns the number queued. Keep any unsent suffix. On `Error::Full`,
  advance the audio clock before retrying. An empty `read` returns `Ok(0)`.
- `raw_bits: true` switches `read` and `write` to one byte per bit, `0` or `1`.
- `link: Link::V42` or `Link::V42bis` requires full duplex, 8N1 byte mode
  and a [compatible standard](modem.md#v42-and-v42bis).
- `max_rate` limits [Auto negotiation](modem.md#v8-data-calls). Leave
  it zero for fixed profiles. `carrier_loss_ms` applies to all profiles.
  Zero keeps the 60 ms default. Both fields apply to PCM and SIP calls.
- `next_event()` returns `Ok(None)` when empty. Use `stats()`, `link_stats()`,
  `tx_bit_rate()` and `rx_bit_rate()` for diagnostics. `reset()` prepares
  the modem for another call.

For in-band keypad tones, use `Dtmf::new(8000, 100, 70, -10.0)?` and
`queue("55#")`. Pass only the prefix returned by `generate` to `detect`.
Give `detect` at least `1 + samples.len() / 160` bytes for ASCII digits.

## Make a SIP call to Go

Start `go run ./examples/sip answer` from the checkout. Run this caller
from your Rust project while the [Go example](sip.md#local-data-call)
is listening:

```rust
use baudtone::{Config, Link, Phone, PhoneConfig, Standard};
use std::io::{Read, Write};

fn main() -> Result<(), Box<dyn std::error::Error>> {
    let phone = Phone::new(PhoneConfig { jitter_ms: 100, ..PhoneConfig::default() })?;
    let cfg = Config {
        standard: Standard::Auto,
        max_rate: 2400,
        carrier_loss_ms: 250,
        link: Link::V42bis,
        ..Config::default()
    };
    let mut call = phone.dial("sip:modem@127.0.0.1:15060", cfg, 30_000)?;
    call.set_deadline(10_000)?;
    let mut msg = [0; 4];
    call.read_exact(&mut msg)?;
    assert_eq!(&msg, b"PING");
    call.write_all(b"PONG")?;
    call.drain(5000)?;
    Ok(())
}
```

For incoming calls, set `PhoneConfig.port` and use `phone.accept(cfg, 30_000)`.
Both methods select the modem role automatically. A `Call` keeps its phone
alive. Dropping the call hangs up. Use `drain` before dropping it to wait
for queued data. `Write::flush` waits indefinitely; `drain` takes its own
timeout. All timeouts are in milliseconds and zero means no time limit.

For a PBX, `let reg = phone.register(uri, 3600, 30, 10_000)?;` requests
a one-hour binding, OPTIONS every 30 seconds and a ten-second setup
timeout. `reg.done()?` reports termination. Drop unregisters; use
`reg.close()?` to check the result. See [media options and statistics](sip.md#rtp-timing-and-statistics).

`Call` and `&Call` implement `std::io::Read` and `Write`, which report
`std::io::Error`. Other operations return `baudtone::Result`. For
negotiated RTP digits use `call.send_dtmf("55#", 2000)` and
`call.read_dtmf(2000)`; each read returns one ASCII byte.

## Fax files

Use the [direct T.38 receiver](fax.md#4-try-direct-t38) with this sender:

```rust
use baudtone::{FaxTransport, Phone, PhoneConfig};

fn main() -> baudtone::Result<()> {
    let phone = Phone::new(PhoneConfig::default())?;
    phone.send_fax("sip:fax@127.0.0.1:15071", "document.tiff", FaxTransport::T38, 120_000)
}
```

To answer, bind a fixed port and call
`phone.receive_fax("new.tiff", FaxTransport::T38, 120_000)?`.
Use `FaxTransport::G711` for an audio route. The timeout covers the whole
call. The receive path must be a new filename; existing files are preserved.
