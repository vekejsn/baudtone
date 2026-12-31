"""Return SpanDSP codewords followed by their reconstructed 16-bit PCM."""
import ctypes as c
import ctypes.util
import sys

lib = c.CDLL(ctypes.util.find_library("spandsp") or "libspandsp.so")
codec, rate, options = sys.argv[1:]
rate, options = int(rate), int(options)
ptr, integer = c.c_void_p, c.c_int


def convert(direction, data):
    func = getattr(lib, codec + "_" + direction)
    func.argtypes = [ptr, ptr, ptr, integer]
    prefix = codec + ("_" + direction if codec == "g722" else "")
    init = getattr(lib, prefix + "_init")
    free = getattr(lib, prefix + "_free")
    free.argtypes = [ptr]
    args = [rate, options] if codec == "g722" else [rate, 0, options]
    init.argtypes = [ptr] + [integer] * len(args)
    init.restype = ptr
    state = init(None, *args)
    if not state:
        raise RuntimeError("SpanDSP codec initialization failed")
    try:
        buf = c.create_string_buffer(8 * len(data) + 32)
        encode = direction == "encode"
        n = func(state, buf, data, len(data) // 2 if encode else len(data))
        if n < 0:
            raise RuntimeError("SpanDSP codec failed")
        return buf.raw[:n if encode else 2*n]
    finally:
        free(state)


pcm = sys.stdin.buffer.read()
packet = convert("encode", pcm)
sys.stdout.buffer.write(packet)
# SpanDSP's packed G.722 reader stops when it consumes the last input
# octet, even if it still has a full word buffered. Supply lookahead.
if codec == "g722" and options == 2 and rate < 64000:
    packet += b"\0"
sys.stdout.buffer.write(convert("decode", packet)[:len(pcm)])
