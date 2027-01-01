# C++14 guide

[Documentation](README.md) / Languages / C++

[`baudtone.hpp`](../include/baudtone.hpp) wraps the
[C ABI](c.md) with move-only objects. Include the C++ header and link
the same library as a C client. You need a C++14 compiler and, to build
the library, Go 1.23+ with CGO and a C compiler.

## Build a local call

Run `make shared` from the repository root. Save this program as
`build/pcm.cpp`. It sends three binary bytes over a pair of V.22bis
modems with V.42bis enabled.

```cpp
#include "baudtone.hpp"
#include <array>
#include <iostream>

int main() {
    try {
        auto cfg = bt_default_config();
        cfg.standard = BT_V22BIS;
        baudtone::Modem caller(cfg, false, BT_V42BIS);
        cfg.role = BT_ANSWER;
        baudtone::Modem answer(cfg, false, BT_V42BIS);

        const std::array<uint8_t, 3> msg{{0, 0x41, 0xff}};
        std::array<uint8_t, 3> got{};
        std::array<int16_t, 160> ab{}, ba{};
        if (caller.write(msg.data(), 3) != 3)
            throw std::runtime_error("short write");
        int used = 0;
        for (int tick = 0; tick < 500; ++tick) {
            caller.transmit(ab.data(), ab.size());
            answer.transmit(ba.data(), ba.size());
            answer.receive(ab.data(), ab.size());
            caller.receive(ba.data(), ba.size());
            used += answer.read(got.data() + used, 3 - used);
            if (used == 3) {
                if (got != msg) throw std::runtime_error("payload mismatch");
                std::cout << used << " bytes at " << answer.rx_bit_rate() << " bps\n";
                return 0;
            }
        }
        throw std::runtime_error("no complete message in 10 s of audio");
    } catch (const std::exception& e) {
        std::cerr << e.what() << '\n';
        return 1;
    }
}
```

Compile and run on Linux:

```sh
c++ -std=c++14 -Wall -Wextra -Iinclude build/pcm.cpp \
  -Lbuild -lbaudtone -Wl,-rpath,"$PWD/build" -o build/pcm-cpp
./build/pcm-cpp
```

Expect `3 bytes at 2400 bps`. The second constructor argument controls
simplex operation. Keep it `false` for LAPM. For a one-way recording
without a return path use `baudtone::Modem modem(cfg, true)` instead.

## Ownership and errors

`Modem`, `SIP`, `Call`, `Registration` and `DTMF` destroy their handles on scope exit, including
during exception unwinding. Transfer ownership with `std::move`. Treat
`native_handle()` as a borrowed ID valid only while its owner is alive.
Never pass that borrowed ID to `bt_destroy`.

The wrapper throws `std::runtime_error` for negative
[ABI results](c.md#handles-and-return-values). It throws `std::invalid_argument`
for a simplex link and `std::length_error` for a DTMF string longer than
256 characters. Successful `read` and `write` return counts. Keep any
unwritten suffix and retry after advancing the audio clock.

## Call a C function through the wrapper

Use the C API for operations without a C++ method, including events, raw
bits. Calls to C functions return status codes directly.
For example, to read modem diagnostics inside the `try` block above:

```cpp
bt_stats_t stats{};
if (bt_stats(answer.native_handle(), &stats) != BT_OK)
    throw std::runtime_error("cannot read modem statistics");
std::cout << stats.framing_errors << " framing errors\n";
```

## SIP data calls

Keep the `SIP` object alive longer than the registration and calls.
For example, with `ip`, `user`, `password` and `uri` supplied by the application:

```cpp
baudtone::SIP phone(baudtone::SIP::Codecs{"PCMA,PCMU", 100}, ip, 0, user, password);
auto reg = phone.register_contact(uri, 3600, 30);
auto cfg = bt_default_config();
cfg.standard = BT_AUTO;
bt_line_options_t line{2400, 250}; // max_rate (bit/s), carrier_loss_ms
auto call = phone.accept(cfg, BT_V42BIS, 30000, line);
call.deadline(10000);
auto stats = call.rtp_stats();
```

Use `phone.dial(destination, cfg, BT_V42BIS, 30000, line)` for outgoing
calls or `baudtone::Modem modem(cfg, false, BT_V42BIS, line)` for PCM.
Omit `line` for library defaults. Only `BT_AUTO` accepts a nonzero
[rate cap](modem.md#v8-data-calls).
Call `drain()` after the last write. `reg.done()` reports termination;
`reg.close()` explicitly checks for registration errors.
For TIFF documents use the [C++ fax methods](fax-api.md#c14) directly.

## Generate and detect keypad tones

The following function takes no input. Add it above `main` and call
`check_keys()` inside the `try` block. `generate` returns a sample count;
`detect` returns a character count. Neither count is a byte size for PCM.

```cpp
void check_keys() {
    baudtone::DTMF tones;
    tones.queue("55#");
    int16_t pcm[160];
    char keys[2]; // 1 + 160 / 160
    std::string result;
    while (int n = tones.generate(pcm, 160)) {
        int count = tones.detect(pcm, n, keys, sizeof keys);
        result.append(keys, count);
    }
    if (result != "55#") throw std::runtime_error("DTMF mismatch");
}
```

The [bundled C++ example](../examples/cpp/loopback.cpp) also checks
move construction, V.21 and DTMF.
