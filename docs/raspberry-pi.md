# Raspberry Pi 4 setup

[Documentation](README.md) / Guides / Raspberry Pi

Use a 64-bit Linux installation on the Pi. The two programs in this
guide run without Go on the board if you build them elsewhere.
`baudtone-pi4` runs calls; `baudtone-pi4.test` measures processing cost.
The Linux **amd64** release archive targets x86-64 computers.

## Build and copy the programs

On the Pi, check the kernel architecture and user space:

```sh
uname -m
getconf LONG_BIT
```

Expect `aarch64` and `64`. Run the following in a BaudTone source checkout
on a computer with Go 1.23 or later. These commands also work on the Pi.

```sh
mkdir -p build
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 GOARM64=v8.0 \
  go build -trimpath -o build/baudtone-pi4 ./cmd/baudtone
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 GOARM64=v8.0 \
  go test -c -o build/baudtone-pi4.test .
```

If you built on another computer, replace `user@raspberrypi.local` with
your SSH destination and copy both files:

```sh
scp build/baudtone-pi4 build/baudtone-pi4.test user@raspberrypi.local:
```

Run the remaining commands **on the Pi**, in the directory containing both
files. That's your home directory after the copy, or `build/` after a
local build.

## Check the audio path

```sh
chmod +x baudtone-pi4 baudtone-pi4.test
./baudtone-pi4 benchmark --standard v32bis --link v42bis \
  --codec pcma --echo 0.35 --echo-delay 20ms --snr 32 \
  --delay 17ms --bytes 32768
```

Look for `14400/14400 bps`, `524288 bits, 0 errors` and `V.42bis TX/RX:
true/true`. This checks 32 KiB each way through a simulated noisy line.
It doesn't use the Pi's audio jack or a network. If the shell reports
`Exec format error`, recheck the architecture and the files you copied.

## Measure one busy endpoint

```sh
./baudtone-pi4.test -test.run '^$' -test.bench '^BenchmarkTransfer$' \
  -test.cpu=1 -test.benchtime=5000x -test.count=3
```

Find the three `v32bis-pcma-echo-v42bis` rows. Take the middle value after
sorting `realtime-%/modem`. That's the average percentage of one 20 ms
audio interval that one endpoint uses, including its share of the simulation.
`ns/op` covers **both** endpoints. A result of `2.0 realtime-%/modem`,
for example, means about 0.4 ms per endpoint every 20 ms.

Use an idle board for the first run. On Raspberry Pi OS, if `vcgencmd`
is available, compare these readings before and after the benchmark:

```sh
vcgencmd measure_temp
vcgencmd measure_clock arm
vcgencmd get_throttled
```

`throttled=0x0` means the board reports no current or past throttle
flags since boot. Record the clock speed and cooling setup when comparing
results. The [ARM64 estimates](performance.md#raspberry-pi-4-estimates)
assume a steady 1.5 GHz.

## Try a serial application

Run this on the Pi to answer one local SIP line automatically:

```sh
./baudtone-pi4 hayes --pty --bind 127.0.0.1:15080 --auto-answer 1 \
  --standard v32bis --link v42bis --retrain --codec pcma
```

In another terminal on the same Pi, start the caller:

```sh
./baudtone-pi4 hayes --pty --bind 127.0.0.1:15081 --server 127.0.0.1:15080 \
  --standard v32bis --link v42bis --retrain --codec pcma
```

Open each printed `/dev/pts/…` path in a separate serial client with
8N1 framing and flow control off. In the calling client, send `ATDT1234`
followed by carriage return. Wait for `CONNECT 14400` on both clients
before typing a message. See [Hayes commands](hayes.md#at-command-reference)
for escape and hangup, or [PBX registration](sip.md#register-with-a-pbx)
to accept calls from another machine.

## Check concurrent load

Start with the smallest Linux simulation:

```sh
./baudtone-pi4.test -test.run '^$' -test.bench '^BenchmarkConcurrentCalls$/^10$' \
  -test.cpu=4 -test.benchtime=500x
```

Ten pairs run **20 modem endpoints**. This test includes echo and PCMA,
but omits SIP, application traffic and V.42bis. Use `^50$` or `^100$`
instead of `^10$` for larger runs. See [concurrent calls](performance.md#concurrent-calls)
for the units. Before choosing a call limit, run your actual workload and
watch for missing RTP samples, retrains and long pauses under sustained load.
