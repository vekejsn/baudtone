//go:build linux || darwin || freebsd || netbsd || openbsd

package hayes

import (
	"errors"
	"io"
	"os"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
	"golang.org/x/term"
)

type port struct {
	*os.File
	tty *os.File
}

func (p *port) Close() error { return errors.Join(p.File.Close(), p.tty.Close()) }

// OpenPTY returns the modem side of a raw serial port and the device name
// for the client. Keep a slave descriptor open between client sessions.
func OpenPTY() (io.ReadWriteCloser, string, error) {
	master, slave, err := pty.Open()
	if err != nil {
		return nil, "", err
	}
	defer master.Close()
	if _, err = term.MakeRaw(int(slave.Fd())); err != nil {
		slave.Close()
		return nil, "", err
	}
	// Re-wrap a nonblocking descriptor so Go's poller can interrupt a
	// pending read on shutdown even while a client still has the PTY open.
	fd, err := unix.FcntlInt(master.Fd(), unix.F_DUPFD_CLOEXEC, 0)
	if err != nil {
		slave.Close()
		return nil, "", err
	}
	if err = unix.SetNonblock(fd, true); err != nil {
		unix.Close(fd)
		slave.Close()
		return nil, "", err
	}
	return &port{os.NewFile(uintptr(fd), master.Name()), slave}, slave.Name(), nil
}
