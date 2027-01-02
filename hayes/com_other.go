//go:build !windows

package hayes

import (
	"errors"
	"io"
)

// OpenCOM opens an existing Windows COM port at baud, binary 8N1 with
// no flow control. Use opposite ends of a virtual pair for local clients.
func OpenCOM(name string, baud int) (io.ReadWriteCloser, error) {
	return nil, errors.New("hayes: COM ports require Windows; use --pty or stdin/stdout")
}
