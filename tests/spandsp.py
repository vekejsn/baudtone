"""Cross-test both wire directions using the system SpanDSP library."""
from array import array
import ctypes as c
import ctypes.util
import random
import unittest
import baudtone as bt


class Spec(c.Structure):
    _fields_ = [("name", c.c_char_p)] + [(s, c.c_int) for s in
                                        ("space", "mark", "level", "threshold", "baud")]


class V8Params(c.Structure):
    _fields_ = [("status", c.c_int), ("gateway", c.c_bool)] + [
        (name, c.c_int32) for name in
        ("tone", "send_ci", "v92", "function", "modes", "protocol", "pstn", "nsf", "pcm", "t66")]


lib = c.CDLL(ctypes.util.find_library("spandsp") or "libspandsp.so")
specs = (Spec * 6).in_dll(lib, "preset_fsk_specs")
ptr, integer = c.c_void_p, c.c_int
get_bit = c.CFUNCTYPE(integer, ptr)
put_bit = c.CFUNCTYPE(None, ptr, integer)
v8_result = c.CFUNCTYPE(None, ptr, c.POINTER(V8Params))
lib.v8_init.argtypes = [ptr, c.c_bool, c.POINTER(V8Params), v8_result, ptr]
lib.v8_init.restype = ptr
lib.v8_free.argtypes = [ptr]
for fn in (lib.v8_tx, lib.v8_rx):
    fn.argtypes = [ptr, ptr, integer]
lib.fsk_tx_init.argtypes = [ptr, c.POINTER(Spec), get_bit, ptr]
lib.fsk_rx_init.argtypes = [ptr, c.POINTER(Spec), integer, put_bit, ptr]
for fn in (lib.fsk_tx_init, lib.fsk_rx_init):
    fn.restype = ptr
for fn in (lib.fsk_tx, lib.fsk_rx):
    fn.argtypes = [ptr, ptr, integer]
for fn in (lib.fsk_tx_free, lib.fsk_rx_free):
    fn.argtypes = [ptr]

lib.v22bis_init.argtypes = [ptr, integer, integer, c.c_bool, get_bit, ptr, put_bit, ptr]
lib.v22bis_init.restype = ptr
lib.v22bis_free.argtypes = [ptr]
lib.v22bis_get_current_bit_rate.argtypes = [ptr]
for fn in (lib.v22bis_tx, lib.v22bis_rx):
    fn.argtypes = [ptr, ptr, integer]

for fn in (lib.dtmf_tx_init, lib.dtmf_rx_init):
    fn.argtypes = [ptr, ptr, ptr]
    fn.restype = ptr
for fn in (lib.dtmf_tx, lib.dtmf_rx, lib.dtmf_tx_put, lib.dtmf_rx_get):
    fn.argtypes = [ptr, ptr, integer]
for fn in (lib.dtmf_tx_free, lib.dtmf_rx_free, lib.v42_free, lib.v42_restart, lib.v42_tx_bit):
    fn.argtypes = [ptr]
get_msg = c.CFUNCTYPE(integer, ptr, ptr, integer)
put_msg = c.CFUNCTYPE(None, ptr, ptr, integer)
lib.v42_init.restype = ptr
lib.v42_init.argtypes = [ptr, c.c_bool, c.c_bool, get_msg, put_msg, ptr]
lib.v42_rx_bit.argtypes = [ptr, integer]


def serial(data):
    return bytes(int(b) for v in data for b in "0" + f"{v:08b}"[::-1] + "1")


class Interop(unittest.TestCase):
    def test_v8(self):
        # Restrict SpanDSP to the V.22 family, forcing BaudTone to skip V.32.
        for role in (bt.ORIGINATE, bt.ANSWER):
            with self.subTest(role=role):
                reports = []
                v22 = 1 << 2

                @v8_result
                def report(_, result):
                    r = result.contents
                    reports.append((r.status, r.function, r.modes))
                    if r.status == 1:  # V8_OFFERED: select the joint menu
                        r.modes &= v22

                # ANSam with reversals, V-series data, no V.92 or T.66.
                params = V8Params(tone=5, v92=-1, function=6, modes=v22, nsf=-1, t66=-1)
                remote = lib.v8_init(None, role == bt.ANSWER, c.byref(params), report, None)
                self.assertTrue(remote)
                try:
                    with bt.Modem(bt.AUTO, role) as m:
                        selected = []
                        for _ in range(800):
                            pcm = array("h", [0]) * 80
                            tx = m.transmit(80)
                            lib.v8_tx(remote, pcm.buffer_info()[0], 80)
                            lib.v8_rx(remote, tx.buffer_info()[0], 80)
                            m.receive(pcm)
                            selected.extend(e.value for e in m.events() if e.type == 15)
                            if selected and reports and reports[-1][0] == 2:
                                break
                        self.assertEqual(selected, [bt.V22BIS], reports)
                        self.assertEqual(reports[-1], (2, 6, v22))
                finally:
                    lib.v8_free(remote)

    def test_dtmf(self):
        digits = b"123A456B789C*0#D00"
        tx = lib.dtmf_tx_init(None, None, None)
        rx = lib.dtmf_rx_init(None, None, None)
        self.assertTrue(tx and rx)
        try:
            with bt.DTMF() as tones:
                lib.dtmf_tx_put(tx, digits, len(digits))
                pcm = array("h", [0]) * 40000
                n = lib.dtmf_tx(tx, pcm.buffer_info()[0], len(pcm))
                self.assertEqual(tones.detect(pcm[:n]), digits.decode())
                tones.queue(digits.decode())
                pcm = tones.generate(40000)
                lib.dtmf_rx(rx, pcm.buffer_info()[0], len(pcm))
                out = c.create_string_buffer(64)
                lib.dtmf_rx_get(rx, out, 63)
                self.assertEqual(out.value, digits)
        finally:
            lib.dtmf_tx_free(tx)
            lib.dtmf_rx_free(rx)

    def test_lapm(self):
        for role in (bt.ORIGINATE, bt.ANSWER):
            for mode in (bt.V42, bt.V42BIS):
                with self.subTest(role=role, mode=mode):
                    self.lapm_exchange(role, mode)

    def lapm_exchange(self, role, mode):
        rng = random.Random(427)
        outgoing, incoming = rng.randbytes(600), rng.randbytes(591)
        src, received = bytearray(incoming), bytearray()

        @get_msg
        def fetch(_, buf, size):
            n = min(size, len(src))
            c.memmove(buf, bytes(src[:n]), n)
            del src[:n]
            return n

        @put_msg
        def deliver(_, buf, size):
            if buf and size > 0:  # NULL denotes a LAPM status notification.
                received.extend(c.string_at(buf, size))

        caller = role == bt.ANSWER
        link = lib.v42_init(None, caller, True, fetch, deliver, None)
        self.assertTrue(link)
        lib.v42_restart(link)
        get = get_bit(lambda _: lib.v42_tx_bit(link))
        put = put_bit(lambda _, bit: lib.v42_rx_bit(link, bit) if bit >= 0 else None)
        remote = lib.v22bis_init(None, 2400, 0, caller, get, None, put, None)
        self.assertTrue(remote)
        try:
            with bt.Modem(bt.V22BIS, role, link=mode) as m:
                m.write(outgoing)
                pcm = array("h", [0]) * 80
                for _ in range(1200):
                    tx = m.transmit(80)
                    lib.v22bis_tx(remote, pcm.buffer_info()[0], 80)
                    lib.v22bis_rx(remote, tx.buffer_info()[0], 80)
                    m.receive(pcm)
                self.assertTrue(m.carrier, [(e.type, e.sample_index) for e in m.events()])
                self.assertEqual(m.read(), incoming)
                self.assertEqual(received, outgoing)
        finally:
            lib.v22bis_free(remote)
            lib.v42_free(link)

    def test_dpsk(self):
        # Exercise the actual training exchange, not just two data-mode codecs.
        # The reference is always a V.22 peer, including Bell cross-calls.
        for standard in (bt.V22, bt.BELL212A):
            for role in (bt.ORIGINATE, bt.ANSWER):
                with self.subTest(standard=standard, role=role):
                    self.exchange(standard, role)

    def test_v22bis(self):
        for standard, maximum in ((bt.V22BIS, 2400), (bt.V22BIS, 1200), (bt.V22, 2400)):
            for role in (bt.ORIGINATE, bt.ANSWER):
                with self.subTest(standard=standard, role=role, maximum=maximum):
                    self.exchange(standard, role, maximum)

    def exchange(self, standard, role, maximum=1200):
        rng = random.Random(819)
        outgoing, incoming = rng.randbytes(256), rng.randbytes(256)
        src = iter(serial(incoming))
        received = bytearray()
        get = get_bit(lambda _: next(src, 1))
        put = put_bit(lambda _, bit: received.append(bit) if bit >= 0 else None)
        remote = lib.v22bis_init(None, maximum, 0, role == bt.ANSWER, get, None, put, None)
        self.assertTrue(remote)
        try:
            with bt.Modem(standard, role) as m:
                m.write(outgoing)
                pcm = array("h", [0]) * 80
                for _ in range(600):
                    tx = m.transmit(80)
                    self.assertEqual(lib.v22bis_tx(remote, pcm.buffer_info()[0], 80), 80)
                    lib.v22bis_rx(remote, tx.buffer_info()[0], 80)
                    m.receive(pcm)
                events = list(m.events())
                self.assertTrue(m.carrier, [(e.type, e.sample_index) for e in events])
                expected = maximum if standard == bt.V22BIS else 1200
                self.assertEqual(lib.v22bis_get_current_bit_rate(remote), expected)
                self.assertEqual((m.tx_bit_rate, m.rx_bit_rate), (expected, expected))
                if standard == bt.V22BIS:
                    self.assertIn(expected, [e.value for e in events if e.type == 12])
                self.assertEqual(m.read(), incoming)
                self.assertTrue(serial(outgoing) in received,
                                f"SpanDSP recovered {len(received)} bits, frame mismatch")
        finally:
            lib.v22bis_free(remote)

    def test_channels(self):
        payload = random.Random(54).randbytes(256)
        frame = serial(payload)
        for i, spec in enumerate(specs):
            with self.subTest(channel=spec.name):
                standard = (bt.V21, bt.V23, bt.BELL103)[i // 2]
                role = (i % 2) ^ (standard == bt.V23)
                baud = spec.baud // 100
                n = (len(frame) * 8000 // baud) + 4000
                src = iter(b"\1" * (baud // 5) + frame)
                get = get_bit(lambda _: next(src, 1))
                tx = lib.fsk_tx_init(None, c.byref(spec), get, None)
                self.assertTrue(tx)
                pcm = array("h", [0]) * n
                try:
                    self.assertEqual(lib.fsk_tx(tx, pcm.buffer_info()[0], n), n)
                    with bt.Modem(standard, 1-role) as m:
                        m.receive(pcm)
                        self.assertEqual(m.read(), payload)
                finally:
                    lib.fsk_tx_free(tx)

                received = bytearray()
                put = put_bit(lambda _, bit: received.append(bit) if bit >= 0 else None)
                rx = lib.fsk_rx_init(None, c.byref(spec), 0, put, None)
                self.assertTrue(rx)
                try:
                    with bt.Modem(standard, role) as m:
                        m.write(payload)
                        pcm = m.transmit(n)
                        lib.fsk_rx(rx, pcm.buffer_info()[0], n)
                        self.assertTrue(frame in received, "SpanDSP failed to recover 8N1 bits")
                finally:
                    lib.fsk_rx_free(rx)


if __name__ == "__main__":
    unittest.main()
