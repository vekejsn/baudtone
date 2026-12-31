//go:build !linux && !darwin && !freebsd && !netbsd && !openbsd

package hayes

import (
	"errors"
	"io"
)

func OpenPTY() (io.ReadWriteCloser, string, error) {
	return nil, "", errors.New("hayes: PTY unavailable on this platform; use a byte stream")
}
