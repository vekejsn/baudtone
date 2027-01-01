# C guide and ABI reference

[Documentation](README.md) / Languages / C

The public [C header](../include/baudtone.h) defines ABI version 1.
Use it with the shared library or archive built from the same checkout.
The library includes the Go runtime. The application owns the PCM and
data buffers; the library owns the objects behind `bt_handle_t`.

## Build and link

Run these commands from the repository root with Go 1.23+, CGO enabled
and a C compiler. On Linux:

```sh
make shared
cc -std=c11 -Wall -Wextra -Iinclude examples/c/loopback.c \
  -Lbuild -lbaudtone -Wl,-rpath,"$PWD/build" -o build/c-loopback
./build/c-loopback
```

The [Bell 103 test](../examples/c/loopback.c) exits silently with status
zero on success. Leave assertions enabled for that test. `-I` locates
the public header; `-L` locates the library at link time. The example
embeds the current `build` directory as a runtime search path.

For a Linux executable linked with the Go archive, name the archive
explicitly so the linker doesn't select the shared library:

```sh
make static
cc -std=c11 -Iinclude examples/c/loopback.c build/libbaudtone.a \
  -pthread -ldl -lm -o build/c-archive
./build/c-archive
```

`make shared` produces `libbaudtone.dylib` on macOS and
`libbaudtone.so` on Linux. On Windows, use a CGO-compatible compiler
and `go build -buildmode=c-shared -o build/baudtone.dll ./bindings/c`.
Match the library architecture to the consuming process.

## Transfer a binary message

Save this as `build/pcm.c` after building the library. It connects a
V.22bis caller and answerer, offers V.42bis and checks all three bytes,
including the leading zero. The loop stops after ten simulated seconds
if the expected bytes never arrive.

```c
#include "baudtone.h"
#include <stdio.h>
#include <string.h>

int main(void) {
    if (bt_abi_version() != BT_ABI_VERSION) return 1;
    bt_config_t cfg = bt_default_config();
    cfg.standard = BT_V22BIS;
    bt_handle_t a = 0, b = 0;
    int rc = bt_create_link(&cfg, BT_V42BIS, &a);
    if (rc < 0) goto cleanup;
    cfg.role = BT_ANSWER;
    rc = bt_create_link(&cfg, BT_V42BIS, &b);
    if (rc < 0) goto cleanup;

    const uint8_t msg[3] = {0, 0x41, 0xff};
    uint8_t got[3];
    int16_t ab[160], ba[160];
    int sent = 0, used = 0;
    for (int tick = 0; tick < 500; ++tick) {
        if (sent < 3) {
            rc = bt_write(a, msg + sent, 3 - sent);
            if (rc >= 0) sent += rc;
            else if (rc != BT_FULL) goto cleanup;
        }
        if ((rc = bt_transmit(a, ab, 160)) < 0 ||
            (rc = bt_transmit(b, ba, 160)) < 0 ||
            (rc = bt_receive(b, ab, 160)) < 0 ||
            (rc = bt_receive(a, ba, 160)) < 0) goto cleanup;
        rc = bt_read(b, got + used, 3 - used);
        if (rc < 0) goto cleanup;
        used += rc;
        if (used == 3) {
            rc = bt_rx_bit_rate(b);
            if (rc < 0) goto cleanup;
            printf("%02x%02x%02x at %d bps\n", got[0], got[1], got[2], rc);
            rc = memcmp(got, msg, sizeof msg) == 0 ? BT_OK : BT_IO;
            goto cleanup;
        }
    }
    rc = BT_TIMEOUT;
cleanup:
    if (b) bt_destroy(b);
    if (a) bt_destroy(a);
    if (rc < 0) fprintf(stderr, "modem error %d\n", rc);
    return rc < 0;
}
```

```sh
cc -std=c11 -Wall -Wextra -Iinclude build/pcm.c -Lbuild -lbaudtone \
  -Wl,-rpath,"$PWD/build" -o build/pcm-c
./build/pcm-c
```

Expected output: `0041ff at 2400 bps`. At 8 kHz the two `int16_t[160]`
buffers each hold 20 ms of audio. Pass **160**, not `sizeof ab` (320
bytes), to the PCM functions.

## Handles and return values

Initialize `bt_config_t` with `bt_default_config()` to set the ABI tag
and defaults. Every successful constructor writes an opaque 64-bit handle
to `out`. Destroy each owned handle once with `bt_destroy`. Keep the
phone alive until you've closed its calls. The library doesn't retain
pointers to caller buffers.

| Handle | Create | Operations |
|---|---|---|
| Modem | `bt_create`, `bt_create_link`, `bt_create_simplex`, `bt_create_ex`, `bt_create_simplex_ex` | `bt_transmit`, `bt_receive`, data queues, `bt_reset`, `bt_next_event`, `bt_stats` |
| Phone | `bt_phone_create`, `bt_phone_create_codecs`, `bt_phone_create_media` | `bt_dial`, `bt_accept`, their `_link` and `_ex` variants, `bt_register` and `bt_fax_*` |
| Registration | `bt_register` | `bt_registration_done`, `bt_destroy` to unregister |
| Connected call | Successful dial or accept | Blocking `bt_call_read`, `bt_call_write`, deadline, drain and RTP DTMF |
| In-band tones | `bt_dtmf_create` | `bt_dtmf_queue`, `bt_dtmf_generate`, `bt_dtmf_detect` |

`bt_tx_bit_rate`, `bt_rx_bit_rate`, `bt_retrains` and `bt_link_stats` accept either
a modem or a call handle. Use `bt_stats` for modem-only PCM counters.

For a PCM modem, `bt_start` is optional. The first write or PCM transfer
starts it. `bt_state` returns the state enum, while `bt_carrier` returns
1 when connected or 0 otherwise. Check both for negative errors.
`bt_send_break(modem, ms)` queues a serial BREAK; raw and LAPM modes
reject it. After `bt_hangup`, read any buffered bytes before `bt_reset`
or `bt_destroy`.

Set `cfg.standard = BT_AUTO` for [V.8 selection](modem.md#v8-data-calls).
On PCM handles, `bt_next_event` reports `BT_STANDARD_SELECTED` with the
local profile in `value`. Read the bit rates after carrier acquisition.

To cap Auto at 2400 bit/s and allow 250 ms below the carrier threshold:

```c
bt_config_t cfg = bt_default_config();
cfg.standard = BT_AUTO;
bt_line_options_t line = {.max_rate = 2400, .carrier_loss_ms = 250};
bt_handle_t modem;
int rc = bt_create_ex(&cfg, BT_V42BIS, &line, &modem);
if (rc != BT_OK) return rc;
/* Drive the modem, then call bt_destroy(modem). */
```

`NULL` or zero fields keep the defaults. For a fixed profile, including
`bt_create_simplex_ex`, leave `max_rate` zero. These new symbols require
a matching library build. The ABI v1 `bt_config_t` layout stays the same.

Check signed results **before** converting to `size_t`. Constructors and
PCM transfers return `BT_OK` on success. Byte and bit transfers return
counts. A positive short write takes precedence over an error; retry only
the remaining suffix. `bt_read` returns zero for an empty queue.
`bt_next_event` returns 1 for an event and 0 when empty.

| Code | Name | Action |
|---:|---|---|
| −1 | `BT_INVALID` | Check ABI, buffer counts, settings or input document. |
| −2 | `BT_BAD_HANDLE` | Check the handle type and lifetime. |
| −3 | `BT_NO_CARRIER` | Reset a disconnected modem or establish another call. |
| −4 | `BT_TIMEOUT` | Check training, setup or the active deadline. |
| −5 | `BT_FULL` | Clock the transmitter or tone generator before retrying. |
| −6 | `BT_WRONG_MODE` | Check raw/serial selection, V.8 capabilities, SIP codecs or RTP event negotiation. |
| −7 | `BT_IO` | Check transport, file or protocol failure. |

## Use a SIP byte stream

1. Call `bt_phone_create("127.0.0.1", port, "", "", 0, &phone)`.
   Use a fixed listening port or zero for an outgoing endpoint. The last
   input prefers PCMA (`0`) or PCMU (`1`) and permits both. Use
   [`bt_phone_create_codecs`](sip.md#codec-negotiation) for an explicit list.
2. With `cfg.standard = BT_V22BIS`, call
   `bt_dial_link(phone, uri, &cfg, BT_V42BIS, 30000, &call)` or
   `bt_accept_link(phone, &cfg, BT_V42BIS, 30000, &call)`.
   Both wait for carrier and link setup. Check `BT_OK` at each step.
   To use the Auto configuration above, substitute
   `bt_dial_ex(phone, uri, &cfg, BT_V42BIS, &line, 30000, &call)` or
   `bt_accept_ex(phone, &cfg, BT_V42BIS, &line, 30000, &call)`.
3. Use `bt_call_deadline(call, 10000)` to bound subsequent reads and
   writes. Accumulate short reads; zero on a nonempty call read means EOF.
   The [local answerer](sip.md#local-data-call) sends four bytes, `PING`,
   and expects `PONG`.
4. Call `bt_call_drain(call, 5000)` after writing, then destroy the call
   and phone. A zero timeout means wait indefinitely; a zero call deadline
   clears the deadline.

To register, call `bt_register(phone, uri, 3600, 30, 10000, &reg)` with
expiry and keepalive in seconds and setup timeout in milliseconds.
`bt_registration_done(reg)` returns 0 while running or 1 on termination.
Check the result of `bt_destroy(reg)` for maintenance or removal errors.
Keep the phone alive until registration and call handles are destroyed.
See [media options and statistics](sip.md#rtp-timing-and-statistics).

For RTP digits use `bt_call_send_dtmf` and `bt_call_read_dtmf` (one
ASCII value). For PCM detection, give `bt_dtmf_detect` at least
`1 + sample_count / 160` bytes of output space. It returns the digit count
without a trailing NUL. See also the [C fax example](fax-api.md#c).
