# Connect a serial application

[Documentation](README.md) / Guides / Hayes modem

`baudtone hayes` presents an AT command port to a serial client. It
routes calls over SIP and switches to a binary byte stream after carrier
acquisition. Use `--com` on Windows or `--pty` on Linux, macOS, FreeBSD,
NetBSD or OpenBSD. Omit both to use stdin and stdout instead.

## Windows COM ports

Extract `baudtone-windows-amd64.zip` or build both programs from the
repository root in PowerShell with Go 1.23 or later:

```powershell
go build -o baudtone.exe ./cmd/baudtone
go build -o bbs.exe ./examples/bbs
```

For a quick test without a serial port, run `.\bbs.exe serve` in one
PowerShell window and `.\bbs.exe dial -max-rate 2400` in another.
Enter a handle, then `stats` and `quit`.

To dial from a serial terminal on the same PC, create a pair with a
Windows virtual null-modem driver. For example, assign `COM10` to
BaudTone and `COM11` to the terminal. BaudTone opens an existing port
exclusively. It doesn't install a virtual port or a Windows TAPI modem.
You can also use a physical serial port and a null-modem cable to another
computer.

Leave `.\bbs.exe serve` running and start the modem in a second window:

```powershell
.\baudtone.exe hayes --com COM10 --baud 115200 --bind 127.0.0.1:15081 --server 127.0.0.1:15070 --standard auto --max-rate 2400 --link v42bis --jitter-buffer 100ms --carrier-loss 250ms
```

Open **COM11** in your terminal at **115200, 8N1, no flow control**.
Send `AT` followed by carriage return. After `OK`, send `ATDT1234`.
Expect `CONNECT 2400` and the [BBS](bbs.md) handle prompt. The serial
speed is independent of the modem rate. Use `--baud 9600` on a slower
serial connection and match that speed on the terminal.

For a remote board, change `--bind` to the local interface IP and port
and `--server` to the remote SIP host and port. To answer incoming calls
instead, use `--auto-answer 1` or send `ATA` after `RING`.

## Connect two local clients

Build the CLI with `make cli`. Start these processes in separate terminals
and leave them running.

**Answering modem**

```sh
build/baudtone hayes --pty --standard v22bis \
  --bind 127.0.0.1:15080 --auto-answer 1
```

**Calling modem**

```sh
build/baudtone hayes --pty --standard v22bis \
  --bind 127.0.0.1:15081 --server 127.0.0.1:15080
```

Each process prints its own device path, such as `/dev/pts/9`, on stdout.
Logs go to stderr. Open the two paths in separate serial clients. Select
raw 8N1 with flow control off. The host terminal's baud setting doesn't
change the negotiated line rate.

1. In the **calling serial client**, enter `AT` followed by carriage
   return. Expect `OK`. If you see doubled characters, disable the
   client's local echo or send `ATE0`.
2. Enter `ATDT1234` followed by carriage return. The caller expands the
   number to `sip:1234@127.0.0.1:15080`. Avoid typing during setup:
   another keypress aborts the call.
3. The answering client reports `RING`; both report `CONNECT 2400`.
   Type a message in either client and check the other one. For manual
   answering, omit `--auto-answer 1` and send `ATA` after `RING`.
4. To hang up, pause input for one second, type `+++` **without pressing
   Enter**, then wait another second for `OK`. Send `ATH` followed by
   carriage return. The PTYs stay open for the next call.

Only terminal-to-modem traffic counts toward the guard interval.
Unguarded pluses pass through as data. After a successful escape, `ATO`
resumes the call and delivers buffered incoming bytes. The buffer holds
8 KiB; exceeding it disconnects the call.

## Options

| Flag | Default | Purpose |
|---|---|---|
| `--pty` | Off | Print a device path instead of using stdin/stdout |
| `--com` | Off | Open a Windows COM port instead of stdin/stdout; incompatible with `--pty` |
| `--baud` | `115200` | Local serial speed for `--com` (8N1, no flow control) |
| `--bind` | `127.0.0.1:5060` | Local SIP UDP address |
| `--server` | Empty | SIP host or `host:port` for numeric dial strings |
| `--auto-answer` | `0` | Rings before pickup; 0 means manual |
| `--standard` | `v22` | Use `auto` for [V.8 and legacy detection](modem.md#v8-data-calls) or select a [fixed profile](modem.md#standards-and-channels) |
| `--max-rate` | `0` | Cap `--standard auto` at 1200, 2400, 4800, 7200, 9600, 12000 or 14400 bit/s |
| `--carrier-loss` | `60ms` | Disconnect after this long below the carrier threshold. Try `250ms` for short audio gaps. |
| `--reverse` | Off | Reverse V.23 channels on both sides |
| `--link` | `off` | `v42` or `v42bis` on compatible modems |
| `--buffer-size` | `8192` | Modem queue bytes per direction. `2048` saves 12 KiB per modem but gives the terminal less time to drain bursts. |
| `--retrain` | Off | [Retrain V.32bis](modem.md#v32bis-retraining) on a degraded line; enable on both ends |
| `--codec` | `pcma,pcmu` | Ordered [SIP audio codecs](sip.md#codec-negotiation), e.g. `pcma,pcmu,g726-40`. A single name pins the codec. |
| `--auto-g711` | Off | Request an allowed G.711 codec on incoming modem or fax tones |
| `--jitter-buffer` | `0` | [RTP playout delay](sip.md#rtp-timing-and-statistics), e.g. `40ms`, up to `200ms` |
| `--register` | Empty | [Register a SIP address](sip.md#register-with-a-pbx) with a PBX |
| `--keepalive` | `0` | Send OPTIONS to the registrar, e.g. every `30s`; requires `--register` |
| `--username` | Empty | Outbound digest user; supply `BAUDTONE_SIP_PASSWORD` in the environment |

`--auto-answer` controls when the terminal picks up. `--standard auto`
controls which modem it tries after pickup. Each Hayes port handles one
call at a time. For several calls on one SIP port, use the
[Go listener](sip.md#listen-for-concurrent-calls-in-go).

Without `--server`, dial an explicit URI: `ATDsip:1234@127.0.0.1:15080`.
`ATDT` routes the dial string to SIP. For keypad tones during an
established call, use the [DTMF APIs](sip.md#keypad-signaling).

With `--register`, the initial registration must succeed before the port
opens. If a refresh or keepalive fails, the modem keeps the port and
active calls open and retries registration after 1, 2, 4, 8, 16, then
30 seconds between attempts. Failures and recovery are logged to stderr.

## AT command reference

Terminate a command line with carriage return. Commands are
case-insensitive; a SIP URI retains its case. A line holds up to 256
bytes. Combine basic commands as in `ATE0V1S0=1`. Put dialing last
because `ATD` consumes the rest of the line.

| Command | Behavior |
|---|---|
| `AT`, `ATI` | Check the port or print `BaudTone` |
| `A/` | Repeat the previous command immediately, without carriage return |
| `ATZ`, `AT&F` | Hang up and restore startup settings |
| `ATD`, `ATDT`, `ATDP` + destination | Dial a number or complete SIP URI |
| `ATA`, `ATH`, `ATO` | Answer, hang up or reject, resume data mode |
| `ATE0`, `ATE1` | Disable or enable command echo (default on) |
| `ATQ0`, `ATQ1` | Show or suppress result codes (default show) |
| `ATV0`, `ATV1` | Numeric or text results (default text) |
| `ATX0`–`ATX4` | Select extended connection and call-progress results (default `X4`) |

Query a register with `ATS12?` or set it with `ATS12=50`.

| Register | Default | Meaning |
|---|---|---|
| `S0` | `--auto-answer` | 0–255 rings, 0 for manual |
| `S1` | 0 | Ring count, read only |
| `S2` | 43 | Escape character (`+`); 128–255 disables escape |
| `S7` | 50 | Setup timeout in seconds, 1–255 |
| `S12` | 50 | Escape guard in 20 ms units, 0–255 |

`ATV0` returns a decimal number followed by carriage return. In text
mode the corresponding result appears between CRLF pairs.

| Number | Result | Number | Result |
|---:|---|---:|---|
| 0 | `OK` | 8 | `NO ANSWER` |
| 1 | `CONNECT` | 10 | `CONNECT 2400` |
| 2 | `RING` | 11 | `CONNECT 4800` |
| 3 | `NO CARRIER` | 12 | `CONNECT 9600` |
| 4 | `ERROR` | 13 | `CONNECT 7200` |
| 5 | `CONNECT 1200` | 14 | `CONNECT 12000` |
| 6 | `NO DIALTONE` | 15 | `CONNECT 14400` |
| 7 | `BUSY` | | |

`X0` suppresses the rate. With `X1`–`X4`, `ATO` reports the current rate
after a retrain. At 300 bit/s the result is always `CONNECT`.
`X2` and `X4` distinguish `NO DIALTONE` from
`NO CARRIER`; `X3` and `X4` distinguish `BUSY`. Hardware control lines,
physical pulse dialing and fax class commands aren't part of this subset.

## Embed the command port in Go

[`hayes.Run`](../hayes/hayes.go) owns the terminal `io.ReadWriteCloser`.
It must support concurrent reads, writes and close. Supply `Config.Line`
with your own `hayes.Line` or the [SIP adapter](../hayes/sipline/line.go)
using `sipline.Line{Phone: phone, Modem: cfg, Server: host}`. Your
application owns the line and phone. `hayes.OpenPTY()` returns the modem
end and client path. On Windows, use `hayes.OpenCOM("COM10", 115200)`
as the terminal. A nil line allows offline command parsing.
