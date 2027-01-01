"""Dial the answering endpoint in examples/sip and reply to PING."""
import baudtone as bt


def read_exact(call, count):
    data = bytearray()
    while len(data) < count:
        chunk = call.read(count - len(data))
        if not chunk:
            raise EOFError("call ended before the complete message arrived")
        data.extend(chunk)
    return bytes(data)


with bt.SIP(jitter_ms=100) as phone:
    with phone.dial("sip:modem@127.0.0.1:15060", bt.AUTO, max_rate=2400, carrier_loss_ms=250,
                    link=bt.V42BIS, timeout_ms=30000) as call:
        call.deadline(10000)
        if read_exact(call, 4) != b"PING":
            raise ValueError("expected PING")
        print(f"Received PING at {call.rx_bit_rate} bps")
        if call.write(b"PONG") != 4:
            raise IOError("short write")
        call.drain(5000)
