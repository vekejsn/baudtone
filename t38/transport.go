package t38

import "io"

// Parameters are negotiated by the signaling layer. MaxDatagram limits
// outgoing UDPTL datagrams. MaxBitRate is the common fax rate ceiling.
type Parameters struct {
	Version, MaxDatagram, MaxBitRate int
}

// Transport reads and writes one UDPTL datagram per call. Close must
// release pending reads and writes. Implementations support one concurrent
// reader and one writer.
type Transport interface {
	io.ReadWriteCloser
	Parameters() Parameters
}
