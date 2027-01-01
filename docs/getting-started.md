# Make your first call

[Documentation](README.md) / Getting started

Start with two modems on one computer. You'll check that they can exchange
bytes, then send a message through the same SIP and RTP code you'd use on
a network. You don't need a phone line, audio device or SIP account.

## Build the command line tool

Run these commands at the root of the BaudTone checkout with Go 1.23 or
later. The first build downloads the Go dependencies.

```sh
go version
CGO_ENABLED=0 go build -o build/baudtone ./cmd/baudtone
build/baudtone standards
```

If you already extracted the Linux x86-64 bundle, run
`build/baudtone standards` from its top directory. The bundle includes the executable;
the Go examples below need the source checkout. For 64-bit ARM Linux,
follow the [Raspberry Pi instructions](raspberry-pi.md).

## Check both directions

```sh
build/baudtone loopback --standard v32bis --link v42bis \
  --codec pcma --echo 0.35 --echo-delay 20ms
```

This command runs both ends of a call. Each modem sends a different
256-byte payload. The simulated line uses G.711 A-law (PCMA) and returns 35%
of each transmitter's amplitude to its own receiver after 20 ms.

```text
v32bis ↔ v32bis (14400/14400 bps): 4096 bits, 0 errors, BER 0, simulated 6.52s, elapsed 20.763087ms
LAPM: 513 information octets, 0 bad frames, 0 retransmissions, V.42bis TX/RX: true/true
```

Read `0 errors` first. BaudTone compared all 4,096 payload bits across
both directions. The two rates describe the modem connection, while
`simulated` counts audio time including setup. Your `elapsed` time will
vary because the simulator runs as fast as the CPU allows.

`--link v42bis` requests V.42 error correction (LAPM) and offers
compression. `true/true` confirms that both directions negotiated
compression. Random data can expand slightly, which explains the 513
information octets for 512 payload bytes.

Now cap the answerer's rate without changing the caller:

```sh
build/baudtone loopback --standard v32bis --peer v32bis-9600 \
  --link v42bis --codec pcma
```

Expect `9600/9600 bps` and `0 errors`. The modems agree on a common rate
during setup. [Retraining](modem.md#v32bis-retraining) handles a different
problem: a line that deteriorates after the connection starts.

## Exchange a message over SIP

Use two terminals in the source checkout. In the first, start the answerer:

```sh
go run ./examples/sip answer
```

Once it prints `Waiting on 127.0.0.1:15060`, run the caller in the other
terminal within one minute:

```sh
go run ./examples/sip dial
```

The answerer sends `PING` first. The caller prints `Received PING at 2400
bps`, replies with `PONG` and waits for acknowledgment. The answerer
prints `Received PONG at 2400 bps`. This example uses V.22bis, which
explains the lower rate. Unlike loopback, the call runs in real time.

If the answerer can't bind, check whether another process uses UDP port
15060. If the caller times out, restart the answerer and check that both
terminals share the same host and network namespace. For a call between
machines, [configure reachable addresses and media ports](sip.md#configure-the-endpoint).

## Choose the next step

| Goal | Start here |
|---|---|
| Keep the Go listener running and answer several calls | [Concurrent calls and V.8](sip.md#listen-for-concurrent-calls-in-go) |
| Try an interactive terminal and exchange posts | [Run a multi-line BBS](bbs.md) |
| Put an existing terminal program online | [Connect two serial clients](hayes.md#connect-two-local-clients) |
| Connect an application that supplies audio | [PCM loop](go.md#exchange-bytes-over-pcm) or [bindings by language](README.md#language-guides) |
| Send your own file through a recorded waveform | [WAV round trip](cli.md#wav-files) |
| Send a document to another endpoint | [First fax call](fax.md#first-call-on-one-computer) |
| Size a deployment | [Measure CPU and memory](performance.md) |
