# Data modem reference

[Documentation](README.md) / Reference / Data modems

Use this page to match two endpoints or to interpret a failed connection.
For a complete program, choose [Go](go.md), [C](c.md), [C++](cpp.md),
[Python](python.md) or [Rust](rust.md). Field names below follow Go's
[`Config`](../config.go). The [binding table](#configuration-by-language)
maps them to other languages.

## Standards and channels

Choose a fixed standard or [automatic selection](#v8-data-calls) on each endpoint. Give the caller the originate
role and its peer the answer role. Each endpoint receives on the other
endpoint's transmit channel. In the frequency columns, a pair denotes
mark/space (binary 1/0); a single value denotes a carrier.

| CLI name | Modulation | Originate TX (bit/s) | Hz | Answer TX (bit/s) | Hz |
|---|---|---:|---|---:|---|
| `v21` | FSK | 300 | 980/1180 | 300 | 1650/1850 |
| `v23` | FSK | 75 | 390/450 | 1200 | 1300/2100 |
| `bell103` | FSK | 300 | 1270/1070 | 300 | 2225/2025 |
| `v22` | DPSK | 1200 | 1200 | 1200 | 2400 |
| `bell212a` | DPSK | 1200 | 1200 | 1200 | 2400 |
| `v22bis` | 16-QAM or DPSK | 2400 or 1200 | 1200 | 2400 or 1200 | 2400 |
| `v32` | Trellis-coded 32-QAM or 4-QAM | 9600 or 4800 | 1800 | 9600 or 4800 | 1800 |
| `v32-4800` | 4-QAM | 4800 | 1800 | 4800 | 1800 |
| `v32bis` | Trellis-coded QAM or 4-QAM | 4800–14400 | 1800 | 4800–14400 | 1800 |

For V.23 with a fast caller, set `ReverseChannels` at **both** ends.
Other standards reject this setting. V.22 and Bell 212A implement their
1200 bit/s modes only. See [fax negotiation](fax.md#fax-negotiation)
for V.17, V.29 and V.27ter.

`Config.Channels()` returns local TX and RX assignments. `Baud` counts
symbols per second. V.22bis carries four bits per symbol at 600 baud in
2400 bit/s mode and two in 1200 bit/s mode. `Channels()` reports the
maximum; read `Stats().TxBitRate` and `RxBitRate` after connection for
the actual rates.

## Configuration by language

The Go and Python examples import `baudtone` as `bt`. For Rust, see
[configuring a PCM modem](rust.md#configure-a-pcm-modem).

| Setting | Go | C and C++ | Python |
|---|---|---|---|
| Start with defaults | `bt.Config{Standard: bt.V21}` | `bt_default_config()` | `bt.Modem()` |
| Negotiate with V.8 | `Standard: bt.Auto` | `standard = BT_AUTO` | `standard=bt.AUTO` |
| Limit Auto to 2400 bit/s | `cfg.SetMaxRate(2400)` | `bt_line_options_t.max_rate` | `max_rate=2400` |
| Select V.22bis | `Standard: bt.V22bis` | `cfg.standard = BT_V22BIS` | `standard=bt.V22BIS` |
| Select V.32 | `Standard: bt.V32` | `cfg.standard = BT_V32` | `standard=bt.V32` |
| Limit V.32 to 4800 bit/s | `Standard: bt.V32At4800` | `cfg.standard = BT_V32_4800` | `standard=bt.V32_4800` |
| Select V.32bis | `Standard: bt.V32bis` | `cfg.standard = BT_V32BIS` | `standard=bt.V32BIS` |
| Limit V.32bis to 12000 bit/s | `Standard: bt.V32bisAt12000` | `cfg.standard = BT_V32BIS_12000` | `standard=bt.V32BIS_12000` |
| Answer role | `Role: bt.Answer` | `cfg.role = BT_ANSWER` | `role=bt.ANSWER` |
| Sample rate | `SampleRate` | `sample_rate` | `sample_rate` |
| Reverse V.23 | `ReverseChannels` | `reverse_channels` | `reverse_channels=True` |
| Seven bits, even parity, one stop | `Serial: bt.Serial7E1()` | `data_bits=7`, `parity=BT_EVEN`, `stop_bits=1` | `serial="7E1"` |
| Unframed bits | `RawBits` | `raw_bits` | `raw_bits=True` |
| Wait for carrier | `Training.WaitCarrier` | `wait_carrier` | `wait_carrier=True` |
| Training lead / timeout | `Training.Lead`, `Training.Timeout` | `lead_ms`, `timeout_ms` | `lead_ms`, `timeout_ms` on `Modem` |
| Skip lead | `Training.Immediate` | `immediate` | `immediate=True` |
| Answer delay / tone duration | `Training.AnswerDelay`, `Training.AnswerTone` | `delay_ms`, `answer_tone_ms` | `delay_ms`, `answer_tone_ms` |
| Transmit level | `TxLevelDBm0` | `tx_level_dbm0` | `tx_level_dbm0` |
| Carrier threshold | `Carrier.ThresholdDBm0` | `threshold_dbm0` | `threshold_dbm0` |
| Carrier-loss timer | `Carrier.Loss` | `bt_line_options_t.carrier_loss_ms` | `carrier_loss_ms=250` |
| One-way recording | `Training.BypassHandshake` | `bt_create_simplex` or `Modem(cfg, true)` | `simplex=True` |
| LAPM with compression offer | `Link: bt.V42bis` | `bt_create_link` or `Modem(cfg, false, BT_V42BIS)` | `link=bt.V42BIS` |
| V.32bis retraining | `Training.AutoRetrain` | OR `BT_AUTO_RETRAIN` into the link argument | `auto_retrain=True` |

Go uses `time.Duration`; native time fields use milliseconds. Python
`SIP.dial` and `SIP.accept` use `timeout_ms` for call setup. SIP chooses
the role, sets `WaitCarrier` and requires 8 kHz byte mode.

The carrier-loss timer measures how long received power stays below the
threshold. Set `carrier_loss_ms` to 1–3600000 on fixed or automatic
profiles. Zero keeps the 60 ms library default. The timer is local to
each receiver and independent of the [RTP jitter buffer](sip.md#rtp-timing-and-statistics).

### Defaults and limits

| Parameter | Default | Range or interpretation |
|---|---|---|
| PCM | 8000 Hz | 8000–192000 Hz, signed 16-bit mono; `Auto`, V.32 and V.32bis require 8000 Hz |
| Serial | 8N1 | 5–8 data bits, none/even/odd parity, 1 or 2 stop bits |
| `BufferSize` | 8192 per direction | 1–16,777,216 bytes, or bits in raw mode |
| `TxLevelDBm0` | −14 dBm0 | −90 to +3; zero selects the default |
| `Carrier.ThresholdDBm0` | −42 dBm0 | −100 to +3; zero selects the default |
| `Carrier.Acquire`, `Carrier.Loss` | 20 ms, 60 ms | Signal qualification and loss confirmation |
| `Training.Lead` | 100 ms | Idle mark before payload; `Immediate` suppresses it |
| `Training.Timeout` | 0 | No initial deadline and 45 s per retrain; a positive duration limits each attempt in received samples |
| `Training.AutoRetrain` | `false` | Enable [V.32bis recovery](#v32bis-retraining) |
| `TimingGain` | 0.18 | Fraction of FSK edge error to correct, greater than 0 and at most 1 |

Go rejects negative training and carrier durations or durations over one
hour. Call `m.Config()` to inspect the effective settings. For serial
framing, Go provides `Serial7E1`, `Serial7O1`, `Serial8N1`, `Serial8E1`
and `Serial8N2`; other combinations use [`serial.Config`](../serial/).

## Lifecycle and clock

```text
application bytes → TX queue → framing/link → Transmit → outgoing PCM
application bytes ← RX queue ← framing/link ← Receive  ← incoming PCM
```

1. Create a modem. `Start` is optional: the first write or PCM call
   starts it. You can queue data before carrier acquisition.
2. Keep calling `Transmit` and `Receive` throughout setup and data
   transfer. Each advances its own clock by the block length. Supply
   actual silence when the input is silent. Skipping calls freezes that clock.
3. Check `Carrier()` for readiness. With `WaitCarrier` off, a one-way
   FSK transmitter can send after its lead even without incoming audio.
   The receiver needs enough idle mark to acquire the carrier.
4. Drain the receive queue and retry partial writes while audio flows.
   `TxIdle()` reports whether the transmitter has finished. Audio already
   in the transport may still be in flight.
5. After hangup, training timeout or carrier loss, use `Reset()` before
   starting another call. `Close()` ends the instance permanently.

The Go modem serializes concurrent calls internally. Each instance has
private signal history and queues. Modems share read-only filter and
training tables. `Reset()` discards queued data and restores the original
rate cap. V.32 and V.32bis reuse the echo and training buffers on reset,
clearing their histories before the next call. The optional link layer
starts fresh. Language wrappers may allocate their own buffers.

For applications that drain the modem regularly, `Config{BufferSize: 2048}`
saves 12 KiB per modem compared with the default pair of 8192-byte queues.
This also lowers the maximum write burst. Check the returned byte count
and retry the unwritten suffix on `ErrFull`.

### Serial, raw and link modes

| Mode | Data units | Receive behavior | BREAK |
|---|---|---|---|
| Serial | One byte per character | Decoder checks start, parity and stop bits | `SendBreak` at the next frame boundary |
| Raw | One byte per bit, value `0` or `1` | Includes idle marks, no serial decoder | Unavailable |
| V.42 / V.42bis | Bytes | Reliable HDLC frames with flow control | Unavailable |

Raw bits are unpacked: ASCII `"01"` contains values 48 and 49 and is
invalid. Use `WriteBits` and `ReadBits` in Go, `bt_write_bits` and
`bt_read_bits` in C. Python's `read` and `write` switch automatically.

## Training and fallback

### V.8 data calls

Set `Standard: bt.Auto` on both modems for ITU-T V.8 negotiation. Use
`--standard auto` for loopback, benchmark and Hayes, or `Standard::Auto`
in Rust. To limit speed while keeping legacy detection, set `max_rate`
on Auto to 1200, 2400, 4800, 7200, 9600, 12000 or 14400 bit/s. Zero
keeps the default offer. Fixed profiles reject nonzero caps. A cap
below 4800 excludes V.32bis, so disable automatic retraining there.
In Go, set `Link` before calling `SetMaxRate`:

```go
cfg := bt.Config{Standard: bt.Auto, Link: bt.V42bis}
cfg.Carrier.Loss = 250 * time.Millisecond
if err := cfg.SetMaxRate(9600); err != nil {
    return err
}
```

`SetMaxRate` replaces `Standards`. For a custom offer, set
`cfg.Standards = []bt.Standard{bt.V32bisAt9600, bt.V22bis}` directly.

The answerer sends a 2100 Hz amplitude-modulated answer tone with phase
reversals (ANSam). The caller sends a call menu (CM) on V.21 channel 1.
The answerer replies with the common capabilities (JM) on channel 2.
Each side requires two identical menus. The caller confirms with CJ.
Only then does the chosen modem train. Optional CI, V.8bis, fax menus
and negotiation of V.34 or higher modes are outside this data profile.

The default preference is V.32bis, V.22bis, duplex V.23, then V.21.
The list restricts the available families; its order does not change
their priority. A V.8 capability bit covers both the base and bis versions.
Use one local profile per family to set a rate cap. `Config().Standard`
stays `Auto`. `Stats().Standard` gives the selected local profile,
`Stats().V8` confirms the exchange, and `TxBitRate` and `RxBitRate`
give the actual rates after training.

With `Link: bt.V42` or `bt.V42bis`, only the V.32 and V.22 families are
available. An incompatible menu or a missing required LAPM capability
returns `bt.ErrMode`. Compression is negotiated later by the link layer.

For peers without V.8, Auto listens for V.32 startup signals and V.21
or V.23 idle marks. An originating Auto modem also recognizes V.22's
answering carrier. An answering Auto modem tries V.22bis after the answer
tone if the caller stays silent and that family is enabled. These legacy
paths report `Stats().V8 == false`. Use a fixed profile for Bell modems,
reversed V.23 or one-way recordings.

Auto requires two-way 8 kHz PCM and controls the answer tone and carrier
wait. `Training.Timeout` covers negotiation and training together. `Reset`
discards the previous selection and starts with the original offer.

### Fixed modem families

**V.22 and Bell 212A.** Both roles must run both PCM directions during
training. The caller waits for an answer, then sends scrambled marks.
The answerer qualifies the marks before sending its own. The caller can
receive before its transmit holdoff ends; queued bytes wait automatically.

V.22 sends unscrambled ones after 75 ms of silence. Go's
`Training.GuardToneHz` accepts 550 or 1800 on the V.22/V.22bis high
channel; zero disables the guard. FSK and V.22 answerers can precede
carrier with silence and a 2100 Hz answer tone. Bell 212A waits two seconds
by default, then sends 2225 Hz until the caller responds. `AnswerDelay`
overrides the delay; Bell 212A ignores `AnswerTone`.

**V.22bis.** The caller offers 2400 bit/s with 100 ms of alternating
`00,11` symbols (S1). If the answerer returns S1, both endpoints train at
1200 bit/s and switch to 16-QAM. Reception opens after 32 consecutive
descrambled ones. A V.22 peer in either role selects 1200 bit/s. There's
no mid-call rate change or retraining.

For one-way DPSK recordings, bypass the handshake and leave `WaitCarrier`
off. Keep the scrambled mark lead for timing and descrambler synchronization.
The [WAV commands](cli.md#wav-files) apply these settings automatically.

**V.32 and V.32bis.** Both ends use 2400 baud on the same 1800 Hz carrier. Supply
8 kHz PCM in both directions. For echo cancellation, call `Transmit`
before `Receive` with matching blocks of up to 160 samples. The answerer
defaults to a 3.3 s answer tone with phase reversals. The modems exchange
timing signals and take turns training. The echo canceller learns a 32 ms
path during single talk. It also trains an 8 ms window around the strongest
reflection. If the short filter predicts the echo about as well, it uses
that filter during duplex data. It bypasses cancellation for digital
silence or when neither filter improves the signal. Retraining repeats
the comparison. Allow at least 10 seconds for setup on a local line.

With a V.32 peer, the modems select trellis-coded 9600 bit/s if
both offer it, otherwise 4800 bit/s when available. Choose `v32-4800`
on either end to force the lower rate. Rust uses `Standard::V32` and
`Standard::V32At4800`.

Two V.32bis peers select the fastest common rate that their receivers
offer after measuring the error on known training symbols. At 7200,
9600, 12000 and 14400 bit/s, trellis coding uses 16, 32, 64 and 128
points respectively. At 4800 bit/s, both standards use four points
without trellis coding. To cap the offer, use `v32bis-12000`,
`v32bis-9600`, `v32bis-7200` or `v32bis-4800`. The same suffixes apply
to the binding names in the table above, e.g. `bt.V32bisAt7200` in Go
or `Standard::V32bisAt7200` in Rust. `v32bis-9600` offers 7200 as a
fallback, whereas `v32` only offers 9600 and 4800.

Both standards require the live handshake and reject `Immediate` and
`BypassHandshake`. V.32 at 9600 bit/s requires trellis coding.

### V.32bis retraining

By default the rate stays fixed after setup. To enable recovery, set
`cfg.Training.AutoRetrain = true` in Go or use `--retrain` in Hayes mode
on both ends. Choose a fixed V.32bis profile or `Auto` with at least one
V.32bis profile in the offer. The default `Auto` offer qualifies.
Retraining stays inactive if the peers settle on another standard.

In Rust use `Config { auto_retrain: true, ..cfg }`. For PCM modems and
SIP calls, read `retrains()` in Rust or C++, `.retrains` in Python or
`bt_retrains(handle, &count)` with a `uint64_t` in C.

Sustained poor reception starts an AA/AC exchange. The requesting modem
lowers its rate cap by one step, down to 4800 bit/s. Both ends train again
and may select a still lower rate. `Stats().Retrains` counts attempts.
Keep pumping PCM while `Carrier()` is false and the reported rates are zero.
Recovery uses a fresh `Training.Timeout` per attempt (45 seconds if unset).
Silence still triggers normal carrier loss.

LAPM keeps its outstanding frames and replays unacknowledged data after
training. V.42bis keeps its compression dictionaries. Without LAPM, noise
and interrupted frames can corrupt or lose data, even if carrier returns.

## V.42 and V.42bis

Enable LAPM on both peers to request error correction. One end can offer
V.42bis while the other requires only V.42. Use 8N1 byte mode with
full-duplex V.22, V.22bis, V.32, V.32bis or Bell 212A. With `Auto`, the
offer is limited to the V.22 and V.32 families.
`Immediate`, simplex operation and raw bits are incompatible with LAPM
(Link Access Procedure for Modems).

| Go | CLI | Connection requirement |
|---|---|---|
| `bt.NoLink` | `off` | Physical carrier only |
| `bt.V42` | `v42` | Establish LAPM |
| `bt.V42bis` | `v42bis` | Establish LAPM and offer compression via XID; plain LAPM if the peer declines compression |

`Carrier()`, SIP setup and the Hayes `CONNECT` result wait for LAPM when
requested. If detection times out, the modem disconnects before sending
queued application data unprotected. Keep the reverse channel active
until `TxIdle()` or stream `Drain` confirms acknowledgment.

The [LAPM implementation](../v42/) uses ODP/ADP detection, SABME/UA
establishment, a 16-bit FCS, modulo-128 numbering and a 15-frame window.
Each information frame carries up to 128 octets. RR/RNR controls flow;
REJ or timer expiry triggers retransmission. The sender retains encoded
frames so retries don't advance the compression dictionary twice.
The sender allows five retries of the oldest unacknowledged frame.
It also replays later frames behind that gap. Those replays count in
`Link.Retransmissions` without using up the later frames' retry budgets.
Selective reject, mid-call link resets and graceful DISC initiation fall
outside this profile.

[V.42bis](../v42bis/) supports 512–2048 codewords and strings of 6–32
bytes. Each direction can switch between compressed and transparent
encoding. Each enabled direction allocates its dictionary at link
establishment, using 4 KiB for 512 codes or 16 KiB for 2048 codes.
Negotiated compression doesn't guarantee smaller payloads.

### Using LAPM with a custom data pump

If you already use `bt.Modem` or `stream.Conn`, set `Config.Link` and let
the modem drive LAPM. Use [`v42.Link`](https://vekejsn.github.io/baudtone/go/baudtone-v42.html#Link)
directly only when your application supplies the physical bit stream.

1. Create one link per endpoint with `v42.New(caller, compression)`.
   After training, call `Start(rate)` with the negotiated **bit/s**, not
   the PCM sample rate or symbol rate.
2. Serialize access to each link. For every transmit bit, call `NextBit`
   even when your source has no bytes. It advances the timers and sends
   acknowledgments. Feed each incoming descrambled bit to `ReceiveBit`.
3. When `ReceiveBit` returns true, call `Read` until it returns zero.
   Leaving data unread can pause the peer. Check `Err()` for a terminal
   failure, including when `Connected()` is still false during setup.
4. After a physical retrain, call `Resume(newRate)` on the same link.
   To finish sending, wait until your source is empty **and** `Idle()`
   is true. Keep both bit clocks running until then.

## Diagnostics

`ReadEvents` drains up to the supplied capacity. Each `SampleIndex`
counts received samples; divide by the sample rate to get seconds.
The queue holds 128 events and overwrites the oldest entry when full.
See [event and statistics definitions](../events.go).

| Observation | Interpretation or next check |
|---|---|
| `TrainingFailed` or rates remain zero | Check opposite roles, channel reversal, sample rates and the idle lead. |
| `StandardSelected` | Auto chose the local profile identified by `Value`. Wait for carrier before reading the line rate. |
| `RateNegotiated` | `Value` gives the negotiated rate in bit/s. A V.22 peer limits V.22bis to 1200. |
| `LinkFailed` after carrier detection | Check the peer's LAPM support and reverse audio path. |
| `FramingErrors` or `ParityErrors` increases | Match serial formats and inspect line noise. |
| `Overflows` increases | In serial/raw mode a full queue drops the new unit. Read more often or increase `BufferSize`. |
| `DroppedEvents` increases | Drain events more often. This counter measures lost notifications, not lost bytes. |
| `Link.BadFrames` increases with no payload errors | Inspect `Link.Retransmissions` for recovered frames. |

`TxBytes` counts serial frames started or bytes passed to LAPM.
`Link.TxOctets` and `RxOctets` count information octets excluding retries;
compare them with application byte counts to measure compression. The
`TxCompression` and `RxCompression` flags show negotiation per direction.

`SignalLevelDBm0` estimates input power. `CarrierFrequency` reports nominal
frequency (mark for FSK); `TimingError` uses fractions of a symbol. For
V.22bis QAM, V.32 and V.32bis, Go also reports `Constellation`, nine half-symbol-spaced
`Equalizer` taps, `FrequencyOffset` in Hz and decision-error `SNR` in dB.
