"""8 kHz PCM or length-prefixed IFP pipe to SpanDSP (libspandsp.so.4)."""
import ctypes as c
import ctypes.util
import os
import struct
import sys

lib = c.CDLL(ctypes.util.find_library("spandsp") or "libspandsp.so")
ptr, integer = c.c_void_p, c.c_int
lib.fax_init.argtypes = [ptr, c.c_bool]
lib.fax_init.restype = ptr
lib.fax_get_t30_state.argtypes = [ptr]
lib.fax_get_t30_state.restype = ptr
lib.fax_set_transmit_on_idle.argtypes = [ptr, c.c_bool]
lib.fax_free.argtypes = [ptr]
lib.fax_tx.argtypes = lib.fax_rx.argtypes = [ptr, ptr, integer]
lib.t30_set_rx_file.argtypes = [ptr, c.c_char_p, integer]
lib.t30_set_tx_file.argtypes = [ptr, c.c_char_p, integer, integer]
lib.t30_set_phase_e_handler.argtypes = [ptr, ptr, ptr]
lib.t30_set_ecm_capability.argtypes = [ptr, c.c_bool]
lib.t30_set_supported_compressions.argtypes = [ptr, integer]
lib.t30_completion_code_to_str.argtypes = [integer]
lib.t30_completion_code_to_str.restype = c.c_char_p
status = None


@c.CFUNCTYPE(None, ptr, integer)
def complete(_, code):
    global status
    status = code


caller = sys.argv[1] == "send"
path = os.fsencode(sys.argv[2])
relay = len(sys.argv) > 3


@c.CFUNCTYPE(integer, ptr, ptr, ptr, integer, integer)
def send_packet(_, user, buf, size, count):
    sys.stdout.buffer.write(struct.pack("!H", size) + c.string_at(buf, size))
    return 0


def run_relay():
    seq = 0
    while header := sys.stdin.buffer.read(2):
        size, = struct.unpack("!H", header)
        if size:
            packet = sys.stdin.buffer.read(size)
            if lib.t38_core_rx_ifp_packet(core, packet, size, seq) < 0:
                sys.exit("SpanDSP rejected IFP")
            seq = (seq + 1) & 65535
        if status is None:
            lib.t38_terminal_send_timeout(fax, 160)
        sys.stdout.buffer.write(bytes(2))
        sys.stdout.buffer.flush()


if relay:
    lib.t38_terminal_init.argtypes = [ptr, c.c_bool, ptr, ptr]
    lib.t38_terminal_init.restype = ptr
    lib.t38_terminal_get_t30_state.argtypes = lib.t38_terminal_get_t38_core_state.argtypes = [ptr]
    lib.t38_terminal_get_t30_state.restype = lib.t38_terminal_get_t38_core_state.restype = ptr
    lib.t38_set_t38_version.argtypes = [ptr, integer]
    lib.t38_terminal_free.argtypes = [ptr]
    lib.t38_core_rx_ifp_packet.argtypes = [ptr, ptr, integer, c.c_uint16]
    lib.t38_terminal_send_timeout.argtypes = [ptr, integer]
    fax = lib.t38_terminal_init(None, caller, send_packet, None)
    state = lib.t38_terminal_get_t30_state(fax)
    core = lib.t38_terminal_get_t38_core_state(fax)
    lib.t38_set_t38_version(core, int(sys.argv[3]))
else:
    fax = lib.fax_init(None, caller)
    lib.fax_set_transmit_on_idle(fax, True)
    state = lib.fax_get_t30_state(fax)


def run_audio():
    pcm = (c.c_int16 * 160)()
    while block := sys.stdin.buffer.read(320):
        if status is None:
            c.memmove(pcm, block, len(block))
            lib.fax_rx(fax, pcm, 160)
            n = lib.fax_tx(fax, pcm, 160)
            sys.stdout.buffer.write(bytes(pcm)[:2*n].ljust(320, b"\0"))
        else:
            sys.stdout.buffer.write(bytes(320))
        sys.stdout.buffer.flush()


try:
    lib.t30_set_ecm_capability(state, True)
    lib.t30_set_supported_compressions(state, 0x02 | 0x04 | 0x08)
    lib.t30_set_phase_e_handler(state, complete, None)
    if caller:
        lib.t30_set_tx_file(state, path, -1, -1)
    else:
        lib.t30_set_rx_file(state, path, -1)
    if relay:
        run_relay()
    else:
        run_audio()
finally:
    if relay:
        lib.t38_terminal_free(fax)
    else:
        lib.fax_free(fax)
if status is None:
    sys.exit("SpanDSP: incomplete fax")
if status:
    sys.exit(lib.t30_completion_code_to_str(status).decode())
