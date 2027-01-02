# SIP calls and media

[Documentation](README.md) / Guides / SIP

The optional [`sip` package](../sip/) uses Diago and sipgo for UDP SIP
signaling. For data calls it connects a byte-mode modem to negotiated RTP audio.
The endpoint also supports raw audio, keypad calls, transparent 64 kbit/s
data and direct T.38 fax.

## Local data call

Run both commands from the repository root in separate terminals. No PBX
or audio device is necessary. Start the answering side first:

```sh
go run ./examples/sip answer
```

When it prints `Waiting on 127.0.0.1:15060`, start the caller within a minute:

```sh
go run ./examples/sip dial
```

The caller prints `Received PING at 2400 bps`. The answerer prints
`Received PONG at 2400 bps`. Both exit after one call. Substitute
the [Python caller](python.md#make-a-sip-call-to-go) for the second
command to exchange the same messages across languages.

The [source](../examples/sip/main.go) shows how the application frames
messages. The answerer sends exactly four bytes. The caller collects all
four with `io.ReadFull`, checks `PING`, writes `PONG` and waits for its
link acknowledgment. The answerer keeps the reverse channel open until
the caller hangs up.

### Listen for concurrent calls in Go

Run the listener instead of `answer`. For example, to allow two calls at once:

```sh
go run ./examples/sip listen -max-calls 2
```

Run `go run ./examples/sip dial` in multiple terminals. Calls count
against the limit from the start of training until close. Extra callers
receive SIP 486 Busy Here. Omit `-max-calls` or set it to `0` for no
application limit. Press Ctrl+C to stop accepting calls and let active
calls finish.

The [listener loop](../examples/sip/main.go) shares one `sip.Phone` and
signaling port. Each `WaitRing` result goes to a goroutine **before**
`ring.Answer` waits up to 15 seconds for carrier and link setup. This lets
other callers train at the same time. Each gets its own modem, RTP session
and `*stream.Conn` implementing `net.Conn`.

To adapt the [example](../examples/sip/main.go), keep the `listen` loop
and replace the PING/PONG exchange in `exchange` with your protocol.
Keep `defer call.Close()` in the per-call function so a completed call
releases its slot. For a single call, `phone.Accept(ctx, cfg)` covers
both the wait for a ring and training with one deadline.

To let each call select its own modem, start the listener with
`go run ./examples/sip listen -v8 -max-calls 2`. Try these callers:

```sh
go run ./examples/sip dial -v8
go run ./examples/sip dial
```

On a clean local call the first pair uses [V.8](modem.md#v8-data-calls)
to select V.32bis at 14400 bit/s. The second caller uses fixed V.22bis
at 2400 bit/s. Both use the same SIP port.

The example sets `Link: bt.V42bis` on both ends. For a plain 8N1 peer
without LAPM, omit `Link` on both ends. SIP negotiates the audio codec;
the modems [negotiate the line rate](modem.md#training-and-fallback)
over that audio.

For an interactive example, [run the bulletin board](bbs.md). It uses
the same call setup with a shared message board and one terminal per call.

## Configure the endpoint

| `sip.Config` field | Default | When to change it |
|---|---|---|
| `BindHost` | `127.0.0.1` | For another machine, bind a reachable local interface IP on **each** host. |
| `BindPort` | `0` | Select a fixed UDP port for inbound calls. Zero asks the OS for a free port. |
| `MuLaw` | `false` | Prefer PCMU over PCMA when `Codecs` is nil. |
| `Codecs` | `nil` | Set an ordered list of permitted audio codecs, overriding `MuLaw`. Use one name to require a specific codec. |
| `Username`, `Password` | Empty | Respond to outgoing digest challenges. |
| `JitterBuffer` | `0` | Set a receive delay of up to 200 ms to absorb packet reordering and track clock drift. |
| `AutoG711` | `false` | Request an allowed G.711 codec when the receiver detects a sustained fax or modem tone. |

Create one phone with `sip.New` and keep it open while calls use it.
Dial a complete URI such as `sip:modem@192.0.2.10:15060`, replacing the
example address with the peer's real address. The SIP port handles
signaling. SDP advertises separate UDP ports for media; both peers must
be able to reach them. Direct calls don't require registration.

The audio interface uses 8 kHz mono with 20 ms writes. For modem data use a
pass-through route without speech transcoding or silence suppression.
`Dial` and `Accept` choose the role and set `Training.WaitCarrier`.
They reject raw bits and sample rates other than 8000 Hz.

## Register with a PBX

Use the local interface IP that the PBX can reach. Replace the example
addresses and set `BAUDTONE_SIP_PASSWORD` in the environment:

```sh
build/baudtone hayes --pty --bind 192.0.2.20:5060 \
  --register sip:301@pbx.example --username 301 --keepalive 30s \
  --server pbx.example --auto-answer 1
```

`--server` routes numeric dial strings. Registration tells the PBX where
to send incoming calls. OPTIONS keepalives use the signaling socket;
they don't provide NAT traversal for media.

In Go, call `Register` once per phone. The context limits setup only:

```go
reg, err := phone.Register(ctx, "sip:301@pbx.example", sip.RegisterOptions{
    Expiry: time.Hour, KeepAlive: 30 * time.Second,
})
if err != nil {
    return err
}
defer reg.Close()
```

The phone requests an hour by default (whole seconds, up to 24 hours).
It refreshes after three quarters of the requested lifetime or the shorter
lifetime the registrar grants. `KeepAlive` defaults to off; use at least
one second when enabled. If maintenance fails, `reg.Done()` closes and
`reg.Close()` returns the error. Closing the registration or phone sends
`Expires: 0` for this contact only. The CLI retries failed maintenance
on the same phone, with delays doubling from one second up to 30 seconds.
Go applications can call `Register` again after `reg.Done()` closes.

## Codec negotiation

The default offer includes **PCMA then PCMU**. On incoming calls BaudTone
selects the first codec in its own list that the caller offered. If the
lists don't overlap, it returns SIP 488. Both endpoints can detect this
with `errors.Is(err, bt.ErrMode)` or `BT_WRONG_MODE` in C. Telephone events negotiate
separately. A training failure alone won't trigger a second offer.

For a route you have tested with ADPCM, add it after G.711:

```go
phone, err := sip.New(sip.Config{
    Codecs: []string{"PCMA", "PCMU", "G726-40", "G722"},
})
```

`ring.AudioCodec()` reports the preferred match before answering, or `""`
if there is none. After setup, `conn.AudioCodec()` and `toneCall.AudioCodec()`
report the RTP encoding name. Check `conn.Stats().TxBitRate` separately
for the modem speed.

| Name | Outgoing RTP payload type | Audio per 20 ms |
|---|---:|---:|
| `PCMA`, `PCMU` | 8, 0 | 160 bytes |
| `L16` | 114 | 320 bytes |
| `G726-16`, `G726-24`, `G726-32`, `G726-40` | 110, 111, 112, 113 | 40, 60, 80, 100 bytes |
| `G722` (alias `g722-64`) | 9 | 160 bytes |

Names are case insensitive. Empty lists, duplicates and unknown names
are configuration errors. Incoming audio can use the peer's dynamic
payload type from 97–127 except 101. Diago reserves 96 and 101.
G.726 uses RFC 3551 packing, distinct from AAL2. G.722 uses its standard
8 kHz RTP clock at 64 kbit/s. BaudTone encodes and decodes the lower
band for its 8 kHz modem interface.

For uncompressed audio, set `Codecs: []string{"L16", "PCMA", "PCMU"}`
on both phones, or use `L16` alone to require it. BaudTone negotiates
`L16/8000` (mono), not the 44.1 kHz formats on static payload types 10
and 11. Each packet carries 160 signed 16-bit samples in network byte
order ([RFC 3551 §4.5.11](https://www.rfc-editor.org/rfc/rfc3551#section-4.5.11)).
That costs 128 kbit/s per direction before headers. `AutoG711` leaves
L16 calls on L16.

**Use G.711 for an unfamiliar route.** ADPCM can distort a modem signal
even when the SIP call connects. [Compare codec profiles](cli.md#line-codecs)
before enabling them. The list applies to all audio on that phone, including
raw audio used by fax. For fax, use a G.711-only phone or direct T.38.
CLEARMODE and T.38 negotiate independently of this list.

| Interface | Configure preferences | Check the selected codec |
|---|---|---|
| Hayes CLI | `--codec pcma,pcmu,g726-40,g722` | |
| Python | `bt.SIP(codecs=["pcma", "pcmu", "g726-40"])` | `call.audio_codec` |
| Rust | `Phone::with_codecs(config, "PCMA,PCMU,G726-40")?` | `call.audio_codec()?` |
| C | `bt_phone_create_codecs(ip, port, user, password, "PCMA,PCMU", &phone)` | `bt_call_codec(call, buf, sizeof buf)` with `char buf[16]` |
| C++14 | `baudtone::SIP phone(baudtone::SIP::Codecs{"PCMA,PCMU"});` | `call.audio_codec()` |

### Change codecs during a call

Use `conn.Renegotiate(ctx, "PCMA")` or `toneCall.Renegotiate(ctx, "PCMA")`
to send a codec-only re-INVITE. For raw PCM, use `audio.(sip.AudioCall)`
to access the same methods. Both endpoints must allow the new codec.
A rejected offer leaves the current codec active. Check for `bt.ErrMode`
on incompatible offers or `sip.ErrOfferPending` for overlapping requests.
If an offer times out after transmission, the accepted answer is unusable,
or acknowledgment fails, the call closes because the peers may be using
different codecs.

Keep the RTP address and port, send/receive direction and negotiated
telephone-event payload unchanged. Use the original or configured payload
mapping. This operation doesn't switch to T.38.

With `AutoG711` (Hayes `--auto-g711`), the first sustained incoming
1100, 2100, 2225 or 2250 Hz tone during PCM reads triggers one automatic
request if the call uses ADPCM and the phone permits G.711. The offer
includes only permitted G.711 codecs. Prefer G.711 at setup when possible:
switching after modem training can interrupt data.

## RTP timing and statistics

Try `JitterBuffer: 40*time.Millisecond` (`--jitter-buffer 40ms`) for two
packets of headroom. The receiver queues up to 32 audio packets and
decodes them in timestamp order. Timed playout fills short gaps with
silence, using the last decoded packet's duration when the queue is empty.
It adjusts its pace for sender clock drift up to ±500 ppm.
After a second without packets it waits for fresh audio. Zero delay skips
timed playout and gap filling. Neither setting reconstructs lost samples.

`RTPStats()` on a Go connection, tone call or `sip.AudioCall` reports
packet counts (`Sent`, `Received`, `Reordered`, `Late`, `Duplicates`,
`Dropped`), missing 8 kHz samples, smoothed `Jitter` and estimated
`ClockDriftPPM`. A positive value means the sender runs faster.
`CodecChanges` counts completed switches and `SwitchFailures` counts
failed automatic requests. RFC 4733 events use a separate queue.

The native bindings report jitter in nanoseconds (`jitter_ns`) and drift
in parts per million (`clock_drift_ppm`). Use matching headers, wrappers
and libraries. The new symbols leave the original ABI v1 structures intact.

| Binding | Playout and automatic switching | Request PCMA | Snapshot |
|---|---|---|---|
| [C](c.md#use-a-sip-byte-stream) | `bt_phone_create_media(ip, port, user, pass, codecs, 40, 1, &phone)` | `bt_call_renegotiate(call, "PCMA", 5000)` | `bt_call_rtp_stats(call, &stats)` |
| [C++](cpp.md#sip-data-calls) | `SIP::Codecs{"G726-40,PCMA", 40, true}` | `call.renegotiate("PCMA")` | `call.rtp_stats()` |
| [Python](python.md#make-a-sip-call-to-go) | `bt.SIP(jitter_ms=40, auto_g711=True)` | `call.renegotiate("PCMA")` | `call.rtp_stats` |
| [Rust](rust.md#make-a-sip-call-to-go) | `PhoneConfig { jitter_ms: 40, auto_g711: true, ..Default::default() }` | `call.renegotiate("PCMA", 5000)?` | `call.rtp_stats()?` |

## Choose the call type

| Media | Outgoing `phone` method | On a pending `ring` | Result |
|---|---|---|---|
| Modem byte stream | `Dial(ctx, uri, cfg)` | `Answer(ctx, cfg)` | `*stream.Conn` |
| Linear audio | `DialAudio(ctx, uri)` | `AnswerAudio(ctx)` | `baudtone.Audio` |
| Keypad and playback | `DialTones(ctx, uri)` | `AnswerTones(ctx)` | `*sip.ToneCall` |
| Transparent octets | `DialClearMode(ctx, uri)` | `AnswerClearMode(ctx)` | `*sip.ClearCall` |
| T.38 fax | `DialT38(ctx, uri)` | `AnswerT38(ctx)` | `t38.Transport` |

For a dedicated listener, `phone.Accept(ctx, cfg)`, `AcceptAudio(ctx)`
and `AcceptT38(ctx)` answer the next call directly. For mixed traffic,
call `ring, err := phone.WaitRing(ctx)` and inspect the offer before
answering. `ring.Caller()` and `Called()` report the From and To users.
`Recipient()` returns the Request-URI user, which can differ after
forwarding. These are signaling fields, not proof of identity.

`OffersClearMode()` and `OffersT38()` identify those media types. A
G.711 offer alone can't distinguish voice, modem or fax. Route it by
destination or your application policy. Answer once or call `ring.Reject()`
for SIP 486. `ring.Done()` closes if the caller withdraws. The
[fax routing example](fax-api.md#go-route-incoming-calls) shows how to
select G.711 or direct T.38.

## Deadlines and delivery

| Phase | Go operation | Scope |
|---|---|---|
| Ringing and setup | Context passed to `Accept` or `Dial` | Wait for SIP and modem setup, including LAPM if selected |
| Stream I/O | `conn.SetDeadline(time.Now().Add(d))` | Pending and subsequent reads and writes until changed; `time.Time{}` clears it |
| Raw audio | `audio.ReadPCM(ctx, pcm)` | Cancel a blocked read without ending the call. Use a fresh context for the next read. |
| Flush | `conn.Drain(ctx)` | Queued bytes through the audio provider; with LAPM, acknowledgment by the remote link |
| Hangup | `conn.Close()` | Release media and modem; `conn.Done()` signals termination |

`Write` queues data. Its deadline applies even while waiting behind a
`Drain`, which uses its own context. A successful `Drain` doesn't prove that the remote
application processed it. Use a reply in the application protocol when
you need that guarantee. `Read` may return part of a message. Use a
length prefix, fixed record size or delimiter and bound the read.
After a remote hangup, `Read` returns bytes already received before it
reports the terminal error. Calling `Close` discards any unread bytes.
Use `SetReadDeadline` and `SetWriteDeadline` for different limits in each
direction. Canceling the setup context after a successful `Dial` or
`Answer` leaves the established call open.

In C the equivalent operations are `bt_call_deadline`,
`bt_call_drain` and `bt_destroy`. In Python use `deadline`, `drain`
and a `with` block. See the [C guide](c.md#use-a-sip-byte-stream).

### Inspect a connected call

| Question | Go API |
|---|---|
| Which addresses carry audio? | `conn.LocalAddr()` and `conn.RemoteAddr()` report RTP endpoints. Use `ring.Caller()` for the SIP From user. |
| Which audio encoding did SIP choose? | `conn.AudioCodec()` reports the RTP codec. `conn.RTPStats()` reports loss, jitter and codec changes. |
| Did V.8 select a modem? | `s := conn.Stats()` gives `s.V8` and the local profile `s.Standard`. A fixed profile or legacy fallback reports `false`. |
| How fast is the line? | `s.TxBitRate` and `s.RxBitRate` can differ. `conn.LineRate()` reports the faster direction. |
| Is the link ready? | `conn.Carrier()` reports readiness. `conn.State()` distinguishes training and disconnection. For V.42, inspect `s.Link` for retransmissions and compression. |

## Keypad signaling

Use RTP telephone events during a modem call. `conn.SendDTMF(ctx, "55#")`
sends RFC 4733 events alongside modem audio. Call `conn.ReadDTMF(ctx)`
for each ASCII character. Use a context deadline; `bt.ErrMode` indicates
that the peer didn't negotiate `telephone-event/8000`.

The outgoing offer uses payload type 101. Incoming calls accept dynamic
mappings 97–127. Each 100 ms digit has a fixed onset timestamp and
redundant end packets. The receiver suppresses duplicate events. Read
regularly: its buffer holds 256 digits and drops new ones when full.

On a `ToneCall` without modem training, choose `SendTones(ctx, "55#",
dtmf.Config{})` and `ReadTone(ctx)` for **audible** in-band digits,
or `SendDTMF` and `ReadDTMF` for RTP events. `PlayPCM(ctx, samples)`
plays signed mono 8 kHz audio. Close the call after playback.

### Generate in-band tones without SIP

This Go function uses `baudtone/dtmf` directly. Keep the same detector
across blocks so a held tone produces one digit. `Generate` fills unused
space with zeroes; pass just the returned length to `Detect`.

```go
func digits() (string, error) {
    tx, err := dtmf.NewGenerator(dtmf.Config{SampleRate: 8000})
    if err != nil {
        return "", err
    }
    rx, err := dtmf.NewDetector(8000)
    if err != nil {
        return "", err
    }
    if err := tx.Queue("55#"); err != nil {
        return "", err
    }
    var pcm [160]int16
    var out []byte
    for {
        n := tx.Generate(pcm[:])
        if n == 0 {
            return string(out), nil
        }
        out = rx.Detect(out, pcm[:n])
    }
}
```

Expected result: `"55#"` and a nil error. The PCM generator and detector
support all 16 keys at 8–192 kHz. See [keypad WAV files](cli.md#keypad-audio)
for tone levels and durations.

## Transparent data with CLEARMODE

Use RFC 4040 when both endpoints need unmodified octets at 64 kbit/s.
Outgoing calls offer only CLEARMODE/8000 at payload type 97. Incoming
calls accept 97–127 except 101 (Diago reserves 96 and 101). Answering a
voice-only offer as CLEARMODE returns SIP 488.

Use one reader and one writer per `ClearCall`. `ReadPacket()` returns
`(sip.ClearPacket, error)`. The packet contains
the payload, sequence number, RTP timestamp and SSRC. Copy `Payload`
before the next read if you need to keep it. `WritePacket(payload)`
sends exactly 160 bytes every 20 ms. Supply idle bytes between frames.
Your application handles bit order, framing and lost packets.
`Close()` unblocks a pending read; `Done()` signals teardown.

## Troubleshooting

| Symptom | First check |
|---|---|
| `address already in use` | Stop the previous example or change both the listener port and destination URI. |
| No incoming ring | Check the bind IP, SIP route and UDP signaling port. Loopback works only on one machine. |
| SIP 486 Busy Here | Check for an explicit `ring.Reject()` or a full listener. `-max-calls` counts calls still training. |
| SIP 488 | Check that both sides permit a common codec or support the selected non-audio media type. |
| `bt.ErrMode` during V.8 | Check `Config.Standards` for a common family. A V.42 or V.42bis endpoint requires LAPM support from its peer. |
| Call answers but no carrier | Verify bidirectional RTP, standard, V.23 channel assignment and [link settings](modem.md#v42-and-v42bis). |
| Short final message | Check the read loop. Keep the peer connected until the writer finishes `Drain`. |
