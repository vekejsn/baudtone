# Send and receive a fax

[Documentation](README.md) · [Application integration](fax-api.md)

Use **G.711** for a SIP route that carries fax tones as audio. Use **direct
T.38** when both endpoints accept an image offer at the start of the call.
The sender and receiver must agree on the transport before fax negotiation
can begin.

## First call on one computer

You need Go 1.23 or later and two terminals in the repository root.
No PBX, phone, audio device or SpanDSP installation is required.

### 1. Build the CLI and create a test document

```sh
make cli
go run ./examples/fax document.tiff
```

The [generator](../examples/fax/main.go) makes two numbered pages. Page 1
has one black bar and page 2 has two. You can substitute your own
[TIFF](#document-requirements). Use fresh filenames each time.

### 2. Start the receiver

In terminal A:

```sh
build/baudtone fax receive --bind 127.0.0.1:15070 --output received.tiff
```

Wait for `Network ready`. If the port is in use, choose a free UDP port
and change the sender's destination to match. The receiver reserves an empty
file before it answers. Wait for `fax receive complete` before opening it.

### 3. Send the document

In terminal B:

```sh
build/baudtone fax send --to sip:fax@127.0.0.1:15070 document.tiff
```

Both programs exit after one call. Check for `fax send complete` and
`fax receive complete`, then open `received.tiff` in a multipage viewer.
For this generated test document you can also run:

```sh
cmp document.tiff received.tiff
```

No output and a zero exit status mean the files match. This byte comparison
works because the example and receiver use the same TIFF writer. For other
files, compare decoded pages: compression, metadata and dimensions may change.

### 4. Try direct T.38

Use the same input but a new destination. Start terminal A first:

```sh
build/baudtone fax receive --t38 --bind 127.0.0.1:15071 --output relay.tiff
```

Then in terminal B:

```sh
build/baudtone fax send --t38 --to sip:fax@127.0.0.1:15071 document.tiff
```

Once terminal A reports `fax receive complete`, compare the files:

```sh
cmp document.tiff relay.tiff
```

## Choosing the transport

| | G.711 (default) | Direct T.38 (`--t38`) |
|---|---|---|
| Initial SIP offer | Audio over RTP | `m=image … udptl t38` |
| Media | PCMA or PCMU, 8 kHz, 20 ms packets | T.38 IFP messages over UDP |
| What the peer must support | The selected G.711 codec and a clean audio path | Initial image offer, transferred TCF and UDPTL redundancy |
| Recovery | Fax error correction (ECM) if negotiated | Up to two preceding IFP messages per datagram, plus ECM if negotiated |

T.38 supports IFP versions 0 and 1. Transferred TCF means the sender sends
the training check through the relay. The application does not switch a
voice call to T.38 with a SIP re-INVITE. If the PBX requires that sequence,
use a G.711 pass-through route or an external gateway. Local TCF and UDPTL
forward error correction (FEC) are unsupported.

### Calling another machine

Replace the loopback addresses on **both** endpoints. For example, with
the receiver on `192.0.2.10` and the sender on `192.0.2.20`:

```sh
# Receiver. Create the directory first.
mkdir -p inbox
build/baudtone fax receive --bind 192.0.2.10:5070 --output inbox

# Sender, on the other host.
build/baudtone fax send --bind 192.0.2.20:0 --to sip:fax@192.0.2.10:5070 document.tiff
```

Use real interface addresses reachable by the other endpoint. The bind
port is the SIP signaling port. The SDP offer and answer specify separate
media ports, which also need bidirectional UDP connectivity. The SIP client
can respond to outgoing digest challenges. It does not automatically
register with a PBX, resolve a telephone number or traverse NAT.

## Fax negotiation

T.30 uses V.21 channel 2 for control and selects a half-duplex modem
for image data. If training fails, the sender tries the next mutually
supported mode.

| Modulation | Rates (bit/s) |
|---|---|
| V.17, trellis-coded QAM | 14400, 12000, 9600, 7200 |
| V.29, differential QAM | 9600, 7200 |
| V.27ter, differential PSK | 4800, 2400 |

The default allows T.4 Modified Huffman (MH), Modified READ (MR) and
T.6 MMR. MMR requires error correction mode (ECM). ECM checks each frame
and requests missing frames, with up to three retransmission rounds per
partial page. This operates independently of UDPTL packet redundancy.
Use [session statistics](fax-api.md#pages-and-diagnostics) to check
which modulation and coding the peers selected.

## CLI reference

Put all flags before the sender's input path. Run
`build/baudtone fax send --help` or `build/baudtone fax receive --help`
for the installed build.

| Option | Default | Meaning |
|---|---|---|
| `--to URI` | Required for send | Complete SIP destination, e.g. `sip:1234@pbx.example` |
| `--output PATH` | Required for receive | New file or existing directory for a timestamped TIFF |
| `--bind IP:port` | Send `127.0.0.1:0`, receive `127.0.0.1:5060` | Local SIP address; `0` chooses an available port |
| `--timeout DURATION` | `15m` | Positive duration including waiting for the call, setup and transfer |
| `--username USER` | Empty | Outgoing digest user; set `BAUDTONE_SIP_PASSWORD` for the password |
| `--register URI` | Empty | [Register with a PBX](sip.md#register-with-a-pbx) before sending or receiving |
| `--keepalive` | `0` | OPTIONS interval, e.g. `30s`; requires `--register` |
| `--jitter-buffer` | `0` | [RTP playout delay](sip.md#rtp-timing-and-statistics) up to `200ms` for G.711; doesn't affect T.38 |
| `--codec` | `pcma,pcmu` | G.711 preference order. Use `pcma` or `pcmu` alone to require A-law or µ-law. |
| `--t38` | Off | Start directly in T.38 mode |
| `--max-rate BPS` | `0` (automatic) | Both roles: `2400`, `4800`, `9600`, `14400`. Send also accepts `7200`, `12000` |
| `--no-v17` | Off | Limit negotiation to V.29 and V.27ter |
| `--mh` | Off | Allow only one-dimensional Modified Huffman coding |
| `--no-ecm` | Off | Disable selective frame retransmission and T.6 MMR |

The receiver never overwrites an existing file. On a handled failure,
including timeout or cancellation, it removes the reserved file. A successful
sender has received fax confirmation; the receiver still has to finish
writing its local file.

## Document requirements

- Input is classic TIFF up to **128 MiB** and **64 pages**. A page may
  contain at most 32 million source pixels and be at most 32,768 pixels wide.
  The reader supports single-strip, 1728-pixel-wide Group 3 TIFF-F, including
  byte-aligned two-dimensional strips.
- The reader scales ordinary input to **1728 pixels wide**, converts it to
  black and white and preserves the pixel aspect of the raster when scaling.
  Each resulting page must contain **1–5000 rows**. For a normal-resolution
  scan, keep the horizontal and vertical resolution tags: a vertical density
  below 75% of the horizontal density selects normal resolution. Missing
  densities default to fine.
- Output is an uncompressed, one-bit TIFF at 204 horizontal dpi and either
  98 (normal) or 196 (fine) vertical dpi. Mixed resolutions can share a
  document. Convert PDFs to TIFF before sending.

## Troubleshooting

| Symptom | First check |
|---|---|
| Receiver exits before ringing | Check that the parent directory exists and the output filename is unused. |
| Caller times out before answer | Confirm the receiver is ready, the URI uses the receiver's SIP port, and both hosts bind reachable IPs. |
| SIP 488 or incompatible media | Check `--t38` on both sides. For G.711, permit a common codec; for T.38, check the initial image offer. |
| Call answers but training fails | Check both media directions. For G.711, avoid transcoding and silence suppression. Retry with `--no-v17 --max-rate 9600`. |
| Pages fail on an older peer | Try `--mh` first. Use `--no-ecm` only to isolate compatibility problems; it removes frame-level recovery. |
| Unsupported document | Check the TIFF limits, source type and page resolution. A peer may also refuse fine resolution. |
| Blank or incomplete output | Wait for receiver completion. Check its exit status and available disk space. |

At 9600 or 7200 bps the sender can still choose V.17. `--max-rate` limits
speed; `--no-v17` excludes the modulation itself. When testing a change,
start a new receiver for each call and change one setting at a time.

## Reproduce the checks

```sh
go test ./fax ./t38 ./modulation/v17
go test ./sip -run TestFaxCall -v
go test -tags interop -count=1 ./fax -run TestSpanDSP -v
```

The last command needs Python 3.9+ and a compatible SpanDSP shared library.
The [PCM tests](../fax/interop_test.go) compare two pages in both directions
at all eight modulation/rate combinations. The [relay tests](../fax/terminal_interop_test.go)
exchange IFP directly with SpanDSP. The [SIP test](../sip/fax_test.go) uses
two local Go endpoints. These checks do not establish compatibility with a
particular external PBX or physical fax machine.
