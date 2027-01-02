# Run a multi-line bulletin board

[Documentation](README.md) / Examples / Bulletin board

The [Go BBS](../examples/bbs/) answers SIP calls on one port. Each caller
gets a separate modem and terminal session. Everyone can read the same
posts and see who else is online. You can try it with three terminals on
one computer, without a PBX.

## Make two calls

In the first terminal, start a two-line board:

```sh
go run ./examples/bbs serve -max-calls 2
```

In a second terminal, call the board:

```sh
go run ./examples/bbs dial
```

Training takes a few seconds. At the handle prompt, enter `Alice`.
After the menu appears, type `post Hello from line one!` and leave the
call open. The board replies `Posted #1.` on a fresh board.

In a third terminal, call with a fixed V.22bis modem:

```sh
go run ./examples/bbs dial -v22bis
```

Enter `Bob`, then try these commands:

```text
bbs> who
Online: Alice, Bob
bbs> read 1
#1 Alice: Hello from line one!
bbs> post Hello Alice!
Posted #2.
```

Back on Alice's line, enter `read` to see both messages. Use `stats`
on each line to compare the calls. On a clean local connection Alice
should see V.8 and V.32bis at 14400 bit/s. Bob should see `V.8: false`
and V.22bis at 2400 bit/s. Both require V.42 error correction (LAPM)
and offer V.42bis compression. `V.42bis TX/RX: true/true` confirms
compression in both directions. The rates and counters are the server's.

To compare uncompressed audio with G.711, start the board with
`serve -max-calls 2 -codec l16,pcma,pcmu` and use `dial -codec l16`
for Alice. Leave Bob's command as above. `stats` should show `L16` for
Alice and `PCMA` for Bob. The audio codec and modem rate are independent.

While both lines are occupied, another `dial` gets **SIP 486 Busy Here**.
Enter `quit` on one line and try again after the call closes. Press
Ctrl+C in the server terminal to stop the board and disconnect callers.

## Terminal commands

Choose a handle of 1–16 ASCII letters, digits, hyphens or underscores.
Handles identify current sessions, not accounts. While Alice is online,
another caller can't use `alice`. Anyone can reuse the handle after logout.
`Q` and `quit` hang up even at the handle prompt.

| Command | Result |
|---|---|
| `R` or `read` | Show the latest five posts, oldest first. |
| `R 12` | Look up post 12 by number. |
| `P hello` or `post hello` | Publish up to 240 printable ASCII characters. |
| `W` or `who` | List signed-in callers. |
| `S` or `stats` | Show the profile, rates, codec, LAPM retries, RTP counters, missing audio, jitter and clock drift. |
| `?` or `help` | Repeat the menu. |
| `Q` or `quit` | Receive a goodbye and hang up. |

Commands are case-insensitive. The server accepts CR, LF and CRLF line
endings. It expects local echo. To use a serial terminal instead of
`dial`, run the [Hayes command port](hayes.md) with:

```sh
go run ./cmd/baudtone hayes --pty --standard auto --link v42bis \
  --bind 127.0.0.1:15081 --server 127.0.0.1:15070
```

Open the printed PTY path in a terminal program using raw 8N1. Enter
`ATDT1234`, wait for `CONNECT` and enable local echo for the BBS.
The example answers any called number on its SIP port.

## Keep posts and configure the lines

The default board keeps the latest 100 posts in memory. Give `-board`
a dedicated JSON file to keep the posts across restarts. Use the same
path when restarting, with only one server writing to that file:

```sh
go run ./examples/bbs serve -board ./messages.json -max-calls 8 -idle 10m
```

The server creates the file on the first successful post. Post numbers
keep increasing as older posts expire. The parent directory must exist
and be writable. A failed save leaves the previous board visible.

| Option | Default | Scope |
|---|---|---|
| `serve -max-calls` | `0` | No application limit. A positive value counts calls from training through hangup. |
| `serve -idle` | `5m` | Time to complete each input line, including login. |
| `serve -bind` | `127.0.0.1:15070` | Local SIP signaling address. |
| `dial -bind` | `127.0.0.1:0` | Caller address. Port zero picks a free port. |
| `dial -to` | `sip:bbs@127.0.0.1:15070` | Destination SIP URI. |
| `-codec` | `pcma,pcmu` | Ordered [SIP audio codecs](sip.md#codec-negotiation) for `serve` or `dial`. A single name requires that codec. |
| `-max-rate` | `14400` | Cap automatic negotiation at 1200, 2400, 4800, 7200, 9600, 12000 or 14400 bit/s. |
| `-v22bis` | Off | Skip V.8 and start V.22bis training directly. Incompatible with a 1200 bit/s cap. |
| `-jitter-buffer` | `100ms` | Local RTP playout delay, up to 200 ms. Zero disables timed playout and gap filling. |
| `-carrier-loss` | `250ms` | How long received power can stay below the carrier threshold before disconnecting. |

For a LAN call, bind each side to its own reachable interface IP and
put the server's address in `-to`. Allow the [RTP media ports](sip.md#configure-the-endpoint)
as well as signaling. Anyone who can reach the board can read and post.

## Call through an analog telephone adapter

Start with G.711 (PCMA or PCMU), 20 ms packets and a physical modem
that supports V.42 LAPM. Disable silence suppression and call waiting on
the adapter. Replace the example address with the server's reachable IP:

```sh
go run ./examples/bbs serve -bind 192.168.1.100:15070 -max-rate 2400 \
  -jitter-buffer 100ms -carrier-loss 250ms -max-calls 8
```

`-max-rate 2400` lets V.8 and legacy V.22bis callers share the board.
Use `-v22bis` instead to test direct training. The four line options
work on both `serve` and `dial`. Each receiver has its own timers. The
server can't extend a physical modem's carrier-loss timer.

Check `stats` during a transfer. If late packets and missing audio rise
together, try a longer jitter buffer. This adds delay and only helps
packets that eventually arrive. The carrier-loss timer lets LAPM retry
after a short silence, at the cost of slower detection of a lost signal.
To compare with the original BBS timings, use
`-jitter-buffer 0 -carrier-loss 60ms`. See the
[simulated line and RTP tests](verification.md#modem-and-rtp-scenarios).

## Adapt the example

- [Call handling](../examples/bbs/main.go) reserves a slot before
  `ring.Answer` and gives training its own 30-second timeout. The listener
  can accept another caller while the first modem trains.
- [Terminal protocol](../examples/bbs/session.go) reads a byte stream,
  so a command can span many modem reads. `Drain` waits for the peer's
  LAPM acknowledgment before the server closes a normal session.
- [Board state](../examples/bbs/board.go) serializes sign-ins and posts.
  The lock is released before a session writes to its modem, so a slow
  reader doesn't hold up other callers.
