"""ctypes bindings for the BaudTone v1 ABI; PCM is native int16 mono."""
from array import array
import ctypes as c
import os
from pathlib import Path
import sys
import weakref

V21, V23, BELL103, V22, BELL212A, V22BIS = 1, 2, 3, 4, 5, 6
V32, V32_4800 = 7, 8
V32BIS, V32BIS_12000, V32BIS_9600, V32BIS_7200, V32BIS_4800 = 9, 10, 11, 12, 13
ORIGINATE, ANSWER = 0, 1
LINK_OFF, V42, V42BIS = 0, 1, 2
_name = {"win32": "baudtone.dll", "darwin": "libbaudtone.dylib"}.get(
    sys.platform, "libbaudtone.so"
)
_local = Path(__file__).resolve().parents[2] / "build" / _name
_lib = c.CDLL(os.environ.get("BAUDTONE_LIB", str(_local) if _local.exists() else _name))
_u, _i, _h, _p = c.c_uint32, c.c_int32, c.c_uint64, c.c_void_p


class _Config(c.Structure):
    _fields_ = [(k, _u) for k in (
        "abi standard role sample_rate data_bits parity stop_bits reverse_channels "
        "raw_bits wait_carrier immediate lead_ms timeout_ms delay_ms answer_tone_ms"
    ).split()] + [("tx_level_dbm0", c.c_double), ("threshold_dbm0", c.c_double)]


class Stats(c.Structure):
    _fields_ = [(k, _h) for k in (
        "rx_bytes tx_bytes rx_bits tx_bits rx_samples tx_samples framing_errors "
        "parity_errors breaks overflows dropped_events"
    ).split()] + [(k, c.c_double) for k in (
        "carrier_frequency signal_level_dbm0 timing_error"
    ).split()]


class LinkStats(c.Structure):
    _fields_ = [(k, _h) for k in (
        "tx_frames rx_frames bad_frames retransmissions tx_octets rx_octets"
    ).split()] + [("tx_compression", _u), ("rx_compression", _u)]


class RTPStats(c.Structure):
    _fields_ = [(k, _h) for k in (
        "received sent reordered late duplicates dropped missing_samples "
        "jitter_ns codec_changes switch_failures"
    ).split()] + [("clock_drift_ppm", c.c_double)]


class Event(c.Structure):
    _fields_ = [("sample_index", _h), ("value", c.c_double), ("type", _i), ("error", _i)]


def _bind(name, args, result=_i):
    fn = getattr(_lib, "bt_" + name)
    fn.argtypes, fn.restype = args, result
    return fn


if _bind("abi_version", [], _u)() != 1:
    raise ImportError("incompatible BaudTone ABI")
_default = _bind("default_config", [], _Config)
_create_link = _bind("create_link", [c.POINTER(_Config), _u, c.POINTER(_h)])
_simplex = _bind("create_simplex", [c.POINTER(_Config), c.POINTER(_h)])
for _key in ("destroy", "reset", "start", "hangup", "carrier", "state", "rx_bit_rate", "tx_bit_rate"):
    _bind(_key, [_h])
for _key in ("receive", "transmit", "read", "write", "read_bits", "write_bits"):
    _bind(_key, [_h, _p, _i])
_bind("stats", [_h, c.POINTER(Stats)])
_bind("link_stats", [_h, c.POINTER(LinkStats)])
_bind("next_event", [_h, c.POINTER(Event)])
_bind("send_break", [_h, _u])
_bind("retrains", [_h, c.POINTER(_h)])
_bind("phone_create_media", [c.c_char_p, c.c_uint16, c.c_char_p, c.c_char_p, c.c_char_p, _u, _u, c.POINTER(_h)])
_bind("register", [_h, c.c_char_p, _u, _u, _u, c.POINTER(_h)])
_bind("registration_done", [_h])
_bind("call_rtp_stats", [_h, c.POINTER(RTPStats)])
_bind("call_renegotiate", [_h, c.c_char_p, _u])
_bind("call_codec", [_h, _p, _i])
_bind("fax_send", [_h, c.c_char_p, c.c_char_p, _u])
_bind("fax_receive", [_h, c.c_char_p, _u])
_bind("fax_send_t38", [_h, c.c_char_p, c.c_char_p, _u])
_bind("fax_receive_t38", [_h, c.c_char_p, _u])
_bind("dial_link", [_h, c.c_char_p, c.POINTER(_Config), _u, _u, c.POINTER(_h)])
_bind("accept_link", [_h, c.POINTER(_Config), _u, _u, c.POINTER(_h)])
_bind("dtmf_create", [_u, _u, _u, c.c_double, c.POINTER(_h)])
_bind("dtmf_queue", [_h, c.c_char_p, _i])
_bind("dtmf_generate", [_h, _p, _i])
_bind("dtmf_detect", [_h, _p, _i, _p, _i])
_bind("call_read", [_h, _p, _i])
_bind("call_write", [_h, _p, _i])
_bind("call_deadline", [_h, _u])
_bind("call_drain", [_h, _u])
_bind("call_send_dtmf", [_h, c.c_char_p, _i, _u])
_bind("call_read_dtmf", [_h, _u])


def _check(code):
    if code < 0:
        raise OSError(code, {
            -1: "invalid argument", -2: "closed modem", -3: "carrier lost",
            -4: "timeout", -5: "queue full", -6: "wrong mode", -7: "I/O error"
        }.get(code, "modem error"))
    return code


def _size(n):
    if not 0 <= n <= 0x7fffffff:
        raise ValueError("invalid length")
    return n


def _config(standard=V21, role=ORIGINATE, sample_rate=8000, serial="8N1", **options):
    cfg = _default()
    if len(serial) != 3:
        raise ValueError("expected serial format such as 8N1")
    options.update(standard=standard, role=role, sample_rate=sample_rate,
                   data_bits=int(serial[0]), parity="NEO".index(serial[1]),
                   stop_bits=int(serial[2]))
    fields = dict(cfg._fields_)
    for key, value in options.items():
        if key == "abi" or key not in fields:
            raise TypeError(key)
        if fields[key] is _u:
            _size(value)
        setattr(cfg, key, value)
    return cfg


class _Resource:
    def __init__(self, handle, owner=None):
        self._handle = handle.value
        self._owner = owner  # Keep the phone alive until its child handle is destroyed.
        self._destroy = weakref.finalize(self, _lib.bt_destroy, self._handle)

    def __enter__(self):
        return self

    def __exit__(self, *exc):
        self.close()

    def close(self):
        code = self._destroy()
        if code is not None:
            self._owner = None
            _check(code)


class DTMF(_Resource):
    """Streaming in-band keypad generation and detection on mono PCM."""
    def __init__(self, sample_rate=8000, tone_ms=100, gap_ms=70, level_dbm0=-10):
        handle = _h()
        _check(_lib.bt_dtmf_create(_size(sample_rate), _size(tone_ms), _size(gap_ms),
                                    level_dbm0, c.byref(handle)))
        super().__init__(handle)

    def queue(self, digits):
        data = digits.encode("ascii")
        _check(_lib.bt_dtmf_queue(self._handle, data, _size(len(data))))

    def generate(self, count):
        pcm = array("h", [0]) * _size(count)
        n = _check(_lib.bt_dtmf_generate(self._handle, pcm.buffer_info()[0], count))
        del pcm[n:]
        return pcm

    def detect(self, pcm):
        if not isinstance(pcm, array) or pcm.typecode != "h":
            pcm = array("h", pcm)
        size = _size(len(pcm))
        buf = c.create_string_buffer(1 + size // 160)
        n = _check(_lib.bt_dtmf_detect(self._handle, pcm.buffer_info()[0], size,
                                       buf, len(buf)))
        return buf.raw[:n].decode("ascii")


def _link(link, auto_retrain):
    if link not in (LINK_OFF, V42, V42BIS):
        raise ValueError("invalid link")
    return link | (0x100 if auto_retrain else 0)


def _string(value):
    if "\0" in value:
        raise ValueError("embedded NUL")
    return value.encode()


class _Line(_Resource):
    @property
    def retrains(self):
        result = _h()
        _check(_lib.bt_retrains(self._handle, c.byref(result)))
        return result.value

    @property
    def link_stats(self):
        result = LinkStats()
        _check(_lib.bt_link_stats(self._handle, c.byref(result)))
        return result

    @property
    def tx_bit_rate(self):
        return _check(_lib.bt_tx_bit_rate(self._handle))

    @property
    def rx_bit_rate(self):
        return _check(_lib.bt_rx_bit_rate(self._handle))


class Modem(_Line):
    def __init__(self, standard=V21, role=ORIGINATE, sample_rate=8000, serial="8N1",
                 simplex=False, link=LINK_OFF, auto_retrain=False, **options):
        cfg = _config(standard, role, sample_rate, serial, **options)
        handle = _h()
        if simplex:
            if link or auto_retrain:
                raise ValueError("LAPM and retraining need full duplex")
            _check(_simplex(c.byref(cfg), c.byref(handle)))
        else:
            _check(_create_link(c.byref(cfg), _link(link, auto_retrain), c.byref(handle)))
        super().__init__(handle)
        self._raw = bool(cfg.raw_bits)

    def reset(self):
        _check(_lib.bt_reset(self._handle))

    def start(self):
        _check(_lib.bt_start(self._handle))

    def hangup(self):
        _check(_lib.bt_hangup(self._handle))

    def send_break(self, ms):
        _check(_lib.bt_send_break(self._handle, _size(ms)))

    @property
    def carrier(self):
        return bool(_check(_lib.bt_carrier(self._handle)))

    @property
    def state(self):
        return _check(_lib.bt_state(self._handle))

    @property
    def stats(self):
        result = Stats()
        _check(_lib.bt_stats(self._handle, c.byref(result)))
        return result

    def events(self):
        while True:
            e = Event()
            if not _check(_lib.bt_next_event(self._handle, c.byref(e))):
                break
            yield e

    def write(self, data):
        fn = _lib.bt_write_bits if self._raw else _lib.bt_write
        data = bytes(data)
        return _check(fn(self._handle, data, _size(len(data))))

    def read(self, size=8192):
        buf = c.create_string_buffer(_size(size))
        fn = _lib.bt_read_bits if self._raw else _lib.bt_read
        n = _check(fn(self._handle, buf, size))
        return buf.raw[:n]

    def receive(self, pcm):
        if not isinstance(pcm, array) or pcm.typecode != "h":
            pcm = array("h", pcm)
        n = _size(len(pcm))
        _check(_lib.bt_receive(self._handle, (c.c_int16 * n).from_buffer(pcm), n))

    def transmit(self, count):
        pcm = array("h", [0]) * _size(count)
        _check(_lib.bt_transmit(self._handle, pcm.buffer_info()[0], count))
        return pcm


class Call(_Line):
    """Blocking byte stream. Writes enqueue data; reads may return short."""

    @property
    def rtp_stats(self):
        result = RTPStats()
        _check(_lib.bt_call_rtp_stats(self._handle, c.byref(result)))
        return result

    def renegotiate(self, codec, timeout_ms=5000):
        _check(_lib.bt_call_renegotiate(self._handle, _string(codec), _size(timeout_ms)))

    @property
    def audio_codec(self):
        buf = c.create_string_buffer(16)
        _check(_lib.bt_call_codec(self._handle, buf, len(buf)))
        return buf.value.decode("ascii")

    def read(self, size=8192):
        buf = c.create_string_buffer(_size(size))
        n = _check(_lib.bt_call_read(self._handle, buf, size))
        return buf.raw[:n]

    def write(self, data):
        data = bytes(data)
        return _check(_lib.bt_call_write(self._handle, data, _size(len(data))))

    def deadline(self, timeout_ms):
        _check(_lib.bt_call_deadline(self._handle, _size(timeout_ms)))

    def drain(self, timeout_ms=30000):
        _check(_lib.bt_call_drain(self._handle, _size(timeout_ms)))

    def send_dtmf(self, keys, timeout_ms=0):
        data = keys.encode("ascii")
        _check(_lib.bt_call_send_dtmf(self._handle, data, _size(len(data)), _size(timeout_ms)))

    def read_dtmf(self, timeout_ms=0):
        return chr(_check(_lib.bt_call_read_dtmf(self._handle, _size(timeout_ms))))


class Registration(_Resource):
    @property
    def done(self):
        return bool(_check(_lib.bt_registration_done(self._handle)))


class SIP(_Resource):
    def __init__(self, bind_ip="127.0.0.1", port=0, username="", password="", mulaw=False, *,
                 codecs=None, jitter_ms=0, auto_g711=False):
        if not 0 <= port <= 65535:
            raise ValueError("invalid port")
        handle = _h()
        if codecs is None:
            codecs = "PCMU,PCMA" if mulaw else "PCMA,PCMU"
        names = codecs if isinstance(codecs, str) else ",".join(codecs)
        _check(_lib.bt_phone_create_media(_string(bind_ip), port, _string(username),
               _string(password), _string(names), _size(jitter_ms), _size(auto_g711), c.byref(handle)))
        super().__init__(handle)

    def register(self, uri, expiry_s=0, keepalive_s=0, timeout_ms=10000):
        handle = _h()
        _check(_lib.bt_register(self._handle, _string(uri), _size(expiry_s), _size(keepalive_s),
                                _size(timeout_ms), c.byref(handle)))
        return Registration(handle, self)

    def dial(self, uri, standard=V21, timeout_ms=30000, link=LINK_OFF, auto_retrain=False, **options):
        cfg, handle = _config(standard, **options), _h()
        _check(_lib.bt_dial_link(self._handle, _string(uri), c.byref(cfg), _link(link, auto_retrain),
                             _size(timeout_ms), c.byref(handle)))
        return Call(handle, self)

    def send_fax(self, uri, path, timeout_ms=900000, *, t38=False):
        """Send a TIFF by G.711 or direct T.38 and wait for confirmation."""
        send = _lib.bt_fax_send_t38 if t38 else _lib.bt_fax_send
        _check(send(self._handle, uri.encode(), os.fsencode(path), _size(timeout_ms)))

    def receive_fax(self, path, timeout_ms=900000, *, t38=False):
        """Answer one G.711 or direct T.38 call and create a new TIFF."""
        receive = _lib.bt_fax_receive_t38 if t38 else _lib.bt_fax_receive
        _check(receive(self._handle, os.fsencode(path), _size(timeout_ms)))

    def accept(self, standard=V21, timeout_ms=0, link=LINK_OFF, auto_retrain=False, **options):
        cfg, handle = _config(standard, **options), _h()
        _check(_lib.bt_accept_link(self._handle, c.byref(cfg), _link(link, auto_retrain),
                               _size(timeout_ms), c.byref(handle)))
        return Call(handle, self)
