"""BaudTone v1 bindings for sample-driven `Modem` instances and `SIP` calls.

Use `with` blocks to release handles. Close calls and registrations before
their phone. A reader and writer can use one `Call` concurrently. Native
failures raise `OSError` with a negative ABI code in `errno`: −1 invalid
argument, −2 closed handle, −3 lost carrier, −4 timeout, −5 full queue,
−6 wrong mode or −7 I/O failure.

Select `AUTO` for V.8 or use `V21`, `V23`, `BELL103`, `V22`, `BELL212A`,
`V22BIS`, `V32`, `V32_4800`, `V32BIS` or a capped `V32BIS_12000`,
`V32BIS_9600`, `V32BIS_7200` or `V32BIS_4800` profile.
"""
from array import array
import ctypes as c
import os
from pathlib import Path
import sys
import weakref

V21, V23, BELL103, V22, BELL212A, V22BIS = 1, 2, 3, 4, 5, 6
V32, V32_4800 = 7, 8
V32BIS, V32BIS_12000, V32BIS_9600, V32BIS_7200, V32BIS_4800 = 9, 10, 11, 12, 13
AUTO = 14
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


class _LineOptions(c.Structure):
    _fields_ = [("max_rate", _u), ("carrier_loss_ms", _u)]

    def __init__(self, max_rate, carrier_loss_ms):
        super().__init__(_size(max_rate), _size(carrier_loss_ms))


class Stats(c.Structure):
    """PCM counts, receive errors and signal measurements since the last reset."""
    _fields_ = [(k, _h) for k in (
        "rx_bytes tx_bytes rx_bits tx_bits rx_samples tx_samples framing_errors "
        "parity_errors breaks overflows dropped_events"
    ).split()] + [(k, c.c_double) for k in (
        "carrier_frequency signal_level_dbm0 timing_error"
    ).split()]


class LinkStats(c.Structure):
    """LAPM frames and octets. Nonzero compression flags indicate active V.42bis."""
    _fields_ = [(k, _h) for k in (
        "tx_frames rx_frames bad_frames retransmissions tx_octets rx_octets"
    ).split()] + [("tx_compression", _u), ("rx_compression", _u)]


class RTPStats(c.Structure):
    """Packet counts, missing 8 kHz samples, jitter in ns and clock drift in ppm."""
    _fields_ = [(k, _h) for k in (
        "received sent reordered late duplicates dropped missing_samples "
        "jitter_ns codec_changes switch_failures"
    ).split()] + [("clock_drift_ppm", c.c_double)]


class Event(c.Structure):
    """Modem event at a receive sample index. Type 15 carries the selected profile in `value`."""
    _fields_ = [("sample_index", _h), ("value", c.c_double), ("type", _i), ("error", _i)]


def _bind(name, args, result=_i):
    fn = getattr(_lib, "bt_" + name)
    fn.argtypes, fn.restype = args, result
    return fn


if _bind("abi_version", [], _u)() != 1:
    raise ImportError("incompatible BaudTone ABI")
_default = _bind("default_config", [], _Config)
_create = _bind("create_ex", [c.POINTER(_Config), _u, c.POINTER(_LineOptions), c.POINTER(_h)])
_simplex = _bind("create_simplex_ex", [c.POINTER(_Config), c.POINTER(_LineOptions), c.POINTER(_h)])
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
_bind("dial_ex", [_h, c.c_char_p, c.POINTER(_Config), _u, c.POINTER(_LineOptions), _u, c.POINTER(_h)])
_bind("accept_ex", [_h, c.POINTER(_Config), _u, c.POINTER(_LineOptions), _u, c.POINTER(_h)])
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
        """Release the native handle. Repeated calls have no effect."""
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
        """Queue ASCII keys (0–9, *, #, A–D). A full queue raises `OSError`."""
        data = digits.encode("ascii")
        _check(_lib.bt_dtmf_queue(self._handle, data, _size(len(data))))

    def generate(self, count):
        """Return up to `count` samples including gaps, or an empty array when idle."""
        pcm = array("h", [0]) * _size(count)
        n = _check(_lib.bt_dtmf_generate(self._handle, pcm.buffer_info()[0], count))
        del pcm[n:]
        return pcm

    def detect(self, pcm):
        """Consume mono signed 16-bit samples and return newly detected keys as a string."""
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
        """Number of retrains recorded on this line."""
        result = _h()
        _check(_lib.bt_retrains(self._handle, c.byref(result)))
        return result.value

    @property
    def link_stats(self):
        """Snapshot of `LinkStats` for the data link."""
        result = LinkStats()
        _check(_lib.bt_link_stats(self._handle, c.byref(result)))
        return result

    @property
    def tx_bit_rate(self):
        """Transmit bits per second, zero before carrier acquisition."""
        return _check(_lib.bt_tx_bit_rate(self._handle))

    @property
    def rx_bit_rate(self):
        """Receive bits per second, zero before carrier acquisition."""
        return _check(_lib.bt_rx_bit_rate(self._handle))


class Modem(_Line):
    """Nonblocking PCM modem. Drive both `transmit` and `receive` throughout a call.

    Set `role` to `ORIGINATE` or `ANSWER`. `AUTO` and the V.32 family need
    duplex 8000 Hz audio. For one-way recordings use `simplex=True` with
    a compatible fixed profile. Set `raw_bits=True` for one bit per byte.
    Otherwise `serial` specifies framing, e.g. `"7E1"`.

    `link=V42` requires LAPM. `V42BIS` also offers compression. Both require
    8N1 byte mode. `auto_retrain=True` enables V.32bis retraining.
    For `AUTO`, `max_rate` caps negotiation at 1200, 2400, 4800, 7200,
    9600, 12000 or 14400 bit/s. Zero keeps the default offer.
    `carrier_loss_ms` sets the local carrier-loss timer (1–3600000 ms,
    zero selects 60 ms). These options also apply to `SIP.dial` and `SIP.accept`.
    Other options: `reverse_channels` (V.23), `wait_carrier`, `immediate`,
    `lead_ms`, `timeout_ms`, `delay_ms`, `answer_tone_ms`, `tx_level_dbm0`
    and `threshold_dbm0`.
    """
    def __init__(self, standard=V21, role=ORIGINATE, sample_rate=8000, serial="8N1",
                 simplex=False, link=LINK_OFF, auto_retrain=False, *,
                 max_rate=0, carrier_loss_ms=0, **options):
        cfg = _config(standard, role, sample_rate, serial, **options)
        line = _LineOptions(max_rate, carrier_loss_ms)
        handle = _h()
        if simplex:
            if link or auto_retrain:
                raise ValueError("LAPM and retraining need full duplex")
            _check(_simplex(c.byref(cfg), c.byref(line), c.byref(handle)))
        else:
            _check(_create(c.byref(cfg), _link(link, auto_retrain), c.byref(line), c.byref(handle)))
        super().__init__(handle)
        self._raw = bool(cfg.raw_bits)

    def reset(self):
        """Discard queues and counters and return to idle with the same configuration."""
        _check(_lib.bt_reset(self._handle))

    def start(self):
        """Start explicitly. The first write or PCM transfer also starts the modem."""
        _check(_lib.bt_start(self._handle))

    def hangup(self):
        """Disconnect. Read buffered input before resetting for another call."""
        _check(_lib.bt_hangup(self._handle))

    def send_break(self, ms):
        """Queue a serial BREAK lasting `ms` milliseconds. Requires framed data without LAPM."""
        _check(_lib.bt_send_break(self._handle, _size(ms)))

    @property
    def carrier(self):
        """True when training and any required link setup have succeeded."""
        return bool(_check(_lib.bt_carrier(self._handle)))

    @property
    def state(self):
        """Numeric ABI state, from idle (0) through connected (5) to disconnected (6)."""
        return _check(_lib.bt_state(self._handle))

    @property
    def stats(self):
        """Return a `Stats` snapshot without clearing counters."""
        result = Stats()
        _check(_lib.bt_stats(self._handle, c.byref(result)))
        return result

    def events(self):
        """Yield and remove queued `Event` records, oldest first."""
        while True:
            e = Event()
            if not _check(_lib.bt_next_event(self._handle, c.byref(e))):
                break
            yield e

    def write(self, data):
        """Queue bytes or unpacked bits (0 or 1). Retry any suffix after the returned count."""
        fn = _lib.bt_write_bits if self._raw else _lib.bt_write
        data = bytes(data)
        return _check(fn(self._handle, data, _size(len(data))))

    def read(self, size=8192):
        """Return up to `size` bytes or unpacked bits immediately. Empty means no data yet."""
        buf = c.create_string_buffer(_size(size))
        fn = _lib.bt_read_bits if self._raw else _lib.bt_read
        n = _check(fn(self._handle, buf, size))
        return buf.raw[:n]

    def receive(self, pcm):
        """Decode a block of signed 16-bit mono samples at the configured sample rate."""
        if not isinstance(pcm, array) or pcm.typecode != "h":
            pcm = array("h", pcm)
        n = _size(len(pcm))
        _check(_lib.bt_receive(self._handle, (c.c_int16 * n).from_buffer(pcm), n))

    def transmit(self, count):
        """Generate exactly `count` signed mono samples as an `array('h')`."""
        pcm = array("h", [0]) * _size(count)
        _check(_lib.bt_transmit(self._handle, pcm.buffer_info()[0], count))
        return pcm


class Call(_Line):
    """Blocking byte stream returned by `SIP.dial` or `SIP.accept`. Drain before closing."""

    @property
    def rtp_stats(self):
        """Return an `RTPStats` snapshot for audio packets."""
        result = RTPStats()
        _check(_lib.bt_call_rtp_stats(self._handle, c.byref(result)))
        return result

    def renegotiate(self, codec, timeout_ms=5000):
        """Request a new RTP codec, e.g. `"PCMA"`, and wait for the SIP response."""
        _check(_lib.bt_call_renegotiate(self._handle, _string(codec), _size(timeout_ms)))

    @property
    def audio_codec(self):
        """Negotiated RTP encoding name, independent of the modem rate."""
        buf = c.create_string_buffer(16)
        _check(_lib.bt_call_codec(self._handle, buf, len(buf)))
        return buf.value.decode("ascii")

    def read(self, size=8192):
        """Wait for up to `size` bytes. A short read is valid. Empty indicates EOF for positive sizes."""
        buf = c.create_string_buffer(_size(size))
        n = _check(_lib.bt_call_read(self._handle, buf, size))
        return buf.raw[:n]

    def write(self, data):
        """Queue data, blocking for space. Check the returned byte count for a short write."""
        data = bytes(data)
        return _check(_lib.bt_call_write(self._handle, data, _size(len(data))))

    def deadline(self, timeout_ms):
        """Set a deadline relative to now for pending and future I/O. Zero clears it."""
        _check(_lib.bt_call_deadline(self._handle, _size(timeout_ms)))

    def drain(self, timeout_ms=30000):
        """Wait for audio delivery and, with LAPM, link acknowledgment. Zero waits indefinitely."""
        _check(_lib.bt_call_drain(self._handle, _size(timeout_ms)))

    def send_dtmf(self, keys, timeout_ms=0):
        """Send 1–256 ASCII keys as negotiated RTP telephone events."""
        data = keys.encode("ascii")
        _check(_lib.bt_call_send_dtmf(self._handle, data, _size(len(data)), _size(timeout_ms)))

    def read_dtmf(self, timeout_ms=0):
        """Wait for one RTP telephone event and return its key as a string."""
        return chr(_check(_lib.bt_call_read_dtmf(self._handle, _size(timeout_ms))))


class Registration(_Resource):
    """Refreshing PBX registration returned by `SIP.register`. Close to unregister."""
    @property
    def done(self):
        """True when the refresh loop has stopped. Close to retrieve any terminal error."""
        return bool(_check(_lib.bt_registration_done(self._handle)))


class SIP(_Resource):
    """UDP phone. Port zero selects an available port on `bind_ip`.

    `codecs` accepts an ordered list or comma-separated names. By default
    offer PCMA then PCMU, reversed with `mulaw=True`. Set `jitter_ms` to
    0–200 for playout buffering and `auto_g711=True` to request G.711 on
    modem or fax tones. A zero operation timeout waits indefinitely.
    """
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
        """Return a `Registration`. Zero expiry requests one hour. Zero keepalive disables OPTIONS."""
        handle = _h()
        _check(_lib.bt_register(self._handle, _string(uri), _size(expiry_s), _size(keepalive_s),
                                _size(timeout_ms), c.byref(handle)))
        return Registration(handle, self)

    def dial(self, uri, standard=V21, timeout_ms=30000, link=LINK_OFF, auto_retrain=False, *,
             max_rate=0, carrier_loss_ms=0, **options):
        """Dial a SIP URI and return a trained `Call`. The timeout covers setup, not stream I/O.

        See `Modem` for `max_rate` (AUTO only) and `carrier_loss_ms`.
        """
        cfg, handle = _config(standard, **options), _h()
        line = _LineOptions(max_rate, carrier_loss_ms)
        _check(_lib.bt_dial_ex(self._handle, _string(uri), c.byref(cfg), _link(link, auto_retrain),
                               c.byref(line), _size(timeout_ms), c.byref(handle)))
        return Call(handle, self)

    def send_fax(self, uri, path, timeout_ms=900000, *, t38=False):
        """Send a TIFF by G.711 or direct T.38 and wait for confirmation."""
        send = _lib.bt_fax_send_t38 if t38 else _lib.bt_fax_send
        _check(send(self._handle, uri.encode(), os.fsencode(path), _size(timeout_ms)))

    def receive_fax(self, path, timeout_ms=900000, *, t38=False):
        """Answer one G.711 or direct T.38 call and create a new TIFF."""
        receive = _lib.bt_fax_receive_t38 if t38 else _lib.bt_fax_receive
        _check(receive(self._handle, os.fsencode(path), _size(timeout_ms)))

    def accept(self, standard=V21, timeout_ms=0, link=LINK_OFF, auto_retrain=False, *,
               max_rate=0, carrier_loss_ms=0, **options):
        """Wait for one incoming call and training. Return a `Call` in the answering role.

        See `Modem` for `max_rate` (AUTO only) and `carrier_loss_ms`.
        """
        cfg, handle = _config(standard, **options), _h()
        line = _LineOptions(max_rate, carrier_loss_ms)
        _check(_lib.bt_accept_ex(self._handle, c.byref(cfg), _link(link, auto_retrain),
                                 c.byref(line), _size(timeout_ms), c.byref(handle)))
        return Call(handle, self)
