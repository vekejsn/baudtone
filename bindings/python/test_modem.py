import gc
import socket
import tempfile
import unittest
from concurrent.futures import ThreadPoolExecutor
from contextlib import contextmanager
from pathlib import Path

import baudtone as bt


def local_port():
    with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as probe:
        probe.bind(("127.0.0.1", 0))
        return probe.getsockname()[1]


@contextmanager
def local_call(standard, timeout_ms, *, mulaw=False, link=bt.LINK_OFF, codecs=None):
    port = local_port()
    uri = f"sip:modem@127.0.0.1:{port}"
    with bt.SIP(port=port, mulaw=mulaw, codecs=codecs) as server, \
            bt.SIP(mulaw=mulaw, codecs=codecs) as client:
        with ThreadPoolExecutor(max_workers=1) as pool:
            incoming = pool.submit(server.accept, standard, timeout_ms, link=link)
            with client.dial(uri, standard, timeout_ms, link=link) as a, incoming.result() as b:
                yield a, b


class ModemTest(unittest.TestCase):
    def test_auto_cap_and_carrier_loss(self):
        # A fixed caller must still train through the capped Auto offer.
        with bt.Modem(bt.V22BIS, link=bt.V42BIS) as a, \
             bt.Modem(bt.AUTO, bt.ANSWER, link=bt.V42BIS, max_rate=2400,
                      carrier_loss_ms=250) as b:
            for _ in range(750):
                x, y = a.transmit(160), b.transmit(160)
                a.receive(y)
                b.receive(x)
                if a.carrier and b.carrier:
                    break
            self.assertTrue(a.carrier and b.carrier)
            self.assertEqual((a.tx_bit_rate, b.rx_bit_rate), (2400, 2400))
            b.receive([0] * 1600)  # 200 ms
            self.assertTrue(b.carrier)
            with self.assertRaises(OSError) as lost:
                b.receive([0] * 2400)
            self.assertEqual(lost.exception.errno, -3)
            with self.assertRaises(OSError) as default_loss:
                a.receive([0] * 1600)
            self.assertEqual(default_loss.exception.errno, -3)

    def test_line_option_validation(self):
        for standard, options in [
            (bt.V22BIS, dict(max_rate=2400)),
            (bt.AUTO, dict(max_rate=3200)),
            (bt.AUTO, dict(max_rate=2400, auto_retrain=True)),
            (bt.V21, dict(carrier_loss_ms=3600001)),
            (bt.V21, dict(simplex=True, carrier_loss_ms=3600001)),
        ]:
            with self.subTest(options=options), self.assertRaises(OSError) as invalid:
                bt.Modem(standard, **options)
            self.assertEqual(invalid.exception.errno, -1)
        with self.assertRaises(ValueError):
            bt.Modem(bt.AUTO, max_rate=2**32 + 2400)

    def test_capped_sip_answer(self):
        port = local_port()
        with bt.SIP(port=port, jitter_ms=100) as server, bt.SIP() as client, \
                ThreadPoolExecutor(max_workers=1) as pool:
            incoming = pool.submit(server.accept, bt.AUTO, 15000, link=bt.V42BIS,
                                   max_rate=2400, carrier_loss_ms=250)
            with client.dial(f"sip:test@127.0.0.1:{port}", bt.AUTO, 15000,
                             link=bt.V42BIS) as a, incoming.result() as b:
                self.assertEqual((a.tx_bit_rate, b.rx_bit_rate), (2400, 2400))

    def test_call_keeps_phone_alive(self):
        port = local_port()
        with ThreadPoolExecutor(max_workers=1) as pool:
            incoming = pool.submit(bt.SIP(port=port).accept, bt.V21, 5000)
            with bt.SIP().dial(f"sip:test@127.0.0.1:{port}", bt.V21, 5000) as a, incoming.result() as b:
                gc.collect()
                b.deadline(2000)
                self.assertEqual(a.write(b"x"), 1)
                self.assertEqual(b.read(1), b"x")
        # Closed call objects should not keep the listening port bound.
        with bt.SIP(port=port):
            pass

    def test_registration_lifetime(self):
        with socket.socket(socket.AF_INET, socket.SOCK_DGRAM) as registrar, \
                bt.SIP(username="modem") as phone, ThreadPoolExecutor(max_workers=1) as pool:
            registrar.bind(("127.0.0.1", 0))
            registrar.settimeout(4)

            def serve():
                for expiry in ("60", "0"):
                    msg, addr = registrar.recvfrom(4096)
                    lines = msg.decode().split("\r\n")
                    self.assertTrue(lines[0].startswith("REGISTER "))
                    self.assertIn("Expires: " + expiry, lines)
                    headers = [x for x in lines if x.startswith(("Via:", "From:", "To:", "Call-ID:", "CSeq:", "Contact:"))]
                    response = "\r\n".join(["SIP/2.0 200 OK", *headers, "Content-Length: 0", "", ""])
                    registrar.sendto(response.encode(), addr)

            served = pool.submit(serve)
            uri = f"sip:modem@127.0.0.1:{registrar.getsockname()[1]}"
            with phone.register(uri, expiry_s=60, timeout_ms=2000) as reg:
                self.assertFalse(reg.done)
            served.result()

    def test_media_options(self):
        with bt.Modem(bt.V32BIS, auto_retrain=True) as modem:
            self.assertEqual(modem.retrains, 0)
        with self.assertRaises(OSError):
            bt.Modem(bt.V21, auto_retrain=True)
        with self.assertRaises(OSError):
            bt.SIP(jitter_ms=201)
        with bt.SIP(jitter_ms=60, auto_g711=True) as phone:
            with self.assertRaises(ValueError):
                phone.register("sip:modem@localhost\0invalid")

    def test_incompatible_codecs(self):
        port = local_port()
        with bt.SIP(port=port, codecs=["pcma"]) as server, bt.SIP(codecs=["pcmu"]) as client, \
                ThreadPoolExecutor(max_workers=1) as pool:
            incoming = pool.submit(server.accept, bt.V21, 3000)
            with self.assertRaises(OSError) as dial:
                client.dial(f"sip:modem@127.0.0.1:{port}", bt.V21, 3000)
            with self.assertRaises(OSError) as accept:
                incoming.result()
            self.assertEqual((dial.exception.errno, accept.exception.errno), (-6, -6))  # BT_WRONG_MODE

    def test_fax_files(self):
        with tempfile.TemporaryDirectory() as directory, bt.SIP() as phone:
            path = Path(directory) / "fax.tiff"
            with self.assertRaises(OSError) as exc:
                phone.receive_fax(path, timeout_ms=100)
            self.assertEqual(exc.exception.errno, -4)
            self.assertFalse(path.exists())
            path.write_bytes(b"invalid")
            with self.assertRaises(OSError) as exc:
                phone.send_fax("sip:fax@127.0.0.1:5099", path, timeout_ms=100)
            self.assertEqual(exc.exception.errno, -1)
            with self.assertRaises(OSError):
                phone.receive_fax(path, timeout_ms=100)
            self.assertEqual(path.read_bytes(), b"invalid")

    def test_dtmf(self):
        with bt.DTMF(sample_rate=48000, tone_ms=50, gap_ms=50) as d:
            with self.assertRaises(OSError):
                d.queue("3X")
            d.queue("55#a")
            result = ""
            while block := d.generate(131):
                result += d.detect(block)
            self.assertEqual(result, "55#A")

    def test_compressed_call(self):
        with local_call(bt.V22BIS, 7000, link=bt.V42BIS, codecs=["g726-40", "pcma"]) as (a, b):
            self.assertEqual((a.audio_codec, b.audio_codec), ("G726-40", "G726-40"))
            data = b"hello\x00\xff" * 140
            b.deadline(5000)
            self.assertEqual(a.write(data), len(data))
            a.send_dtmf("55#D", 2000)
            self.assertEqual("".join(b.read_dtmf(500) for _ in range(4)), "55#D")
            a.drain(5000)
            self.assertTrue(a.link_stats.tx_compression and b.link_stats.rx_compression)
            self.assertLess(a.link_stats.tx_octets, len(data))
            self.assertEqual(b.read(len(data)), data)
            self.assertGreater(a.rtp_stats.sent, 0)
            self.assertGreater(b.rtp_stats.received, 0)
            a.renegotiate("PCMA")
            self.assertEqual((a.audio_codec, b.audio_codec), ("PCMA", "PCMA"))
            self.assertEqual(a.rtp_stats.codec_changes, 1)

    def test_phase_simplex(self):
        for standard in (bt.V22, bt.BELL212A, bt.V22BIS):
            rate = 48000 if standard == bt.V22BIS else 8000
            with bt.Modem(standard, sample_rate=rate, simplex=True) as a, \
                 bt.Modem(standard, bt.ANSWER, rate, simplex=True) as b:
                payload = bytes(range(64))
                a.write(payload)
                b.receive(a.transmit(rate))
                self.assertEqual(b.read(), payload)
                self.assertEqual(b.rx_bit_rate, 2400 if standard == bt.V22BIS else 1200)

    def test_sip(self):
        with local_call(bt.BELL103, 5000, mulaw=True) as (a, b):
            self.assertEqual(a.audio_codec, "PCMU")
            b.deadline(2000)
            self.assertEqual(a.write(b"\xff"), 1)
            b.send_dtmf("*", 1000)
            self.assertEqual(a.read_dtmf(500), "*")
            a.drain(2000)
            self.assertEqual(b.read(1), b"\xff")

    def test_reverse(self):
        with bt.Modem(bt.V23, reverse_channels=True) as a, \
             bt.Modem(bt.V23, bt.ANSWER, reverse_channels=True) as b:
            payload = bytes(range(100))
            self.assertEqual(a.write(payload), 100)
            b.receive(a.transmit(8000))
            self.assertTrue(b.carrier)
            self.assertEqual(b.read(), payload)
            self.assertEqual(b.stats.rx_bytes, 100)
            self.assertIn(6, [e.type for e in b.events()])
            b.reset()
            self.assertFalse(b.carrier)
        with self.assertRaises(OSError):
            a.write(b"x")

    def test_bits(self):
        with bt.Modem(raw_bits=True) as a, bt.Modem(role=bt.ANSWER, raw_bits=True) as b:
            bits = bytes([0, 1, 1, 0, 1, 0]) * 10
            a.write(bits)
            b.receive(a.transmit(4000))
            self.assertIn(bits, b.read())
