"""Use SpanDSP's standalone V.42bis codec as a binary filter for Go tests."""
import ctypes as c
import ctypes.util
import sys

lib = c.CDLL(ctypes.util.find_library("spandsp") or "libspandsp.so")
ptr, integer = c.c_void_p, c.c_int
put = c.CFUNCTYPE(None, ptr, ptr, integer)
sink = put(lambda _, data, n: sys.stdout.buffer.write(c.string_at(data, n)))
lib.v42bis_init.restype = ptr
lib.v42bis_init.argtypes = [ptr, integer, integer, integer, put, ptr, integer, put, ptr, integer]
lib.v42bis_free.argtypes = [ptr]
method = getattr(lib, "v42bis_" + sys.argv[1])
method.argtypes = [ptr, ptr, integer]
flush = getattr(lib, "v42bis_" + sys.argv[1] + "_flush")
flush.argtypes = [ptr]
state = lib.v42bis_init(None, 3, int(sys.argv[2]), int(sys.argv[3]), sink, None, 512, sink, None, 512)
if not state:
    raise RuntimeError("v42bis_init failed")
try:
    data = sys.stdin.buffer.read()
    if method(state, data, len(data)) or flush(state):
        raise RuntimeError("SpanDSP codec error")
finally:
    lib.v42bis_free(state)
