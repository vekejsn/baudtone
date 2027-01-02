package hayes

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// OpenCOM opens an existing Windows serial port exclusively, in binary
// 8N1 mode with no flow control. For a virtual null-modem pair, give Run
// one end and connect the terminal program to the other.
func OpenCOM(name string, baud int) (io.ReadWriteCloser, error) {
	name = strings.ToUpper(name)
	number, err := strconv.ParseUint(strings.TrimPrefix(name, "COM"), 10, 16)
	if err != nil || number == 0 || name != fmt.Sprintf("COM%d", number) {
		return nil, fmt.Errorf("hayes: expected a COM port such as COM10, got %q", name)
	}
	if baud <= 0 || uint64(baud) > 0xffffffff {
		return nil, fmt.Errorf("hayes: invalid serial speed %d", baud)
	}
	// The Win32 device prefix works for port numbers above nine too.
	path, err := windows.UTF16PtrFromString(`\\.\` + name)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OVERLAPPED, 0)
	if err != nil {
		return nil, fmt.Errorf("hayes: open %s: %w", name, err)
	}
	if err := configureCOM(h, uint32(baud)); err != nil {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("hayes: configure %s: %w", name, err)
	}
	return &comPort{handle: h}, nil
}

func configureCOM(h windows.Handle, baud uint32) error {
	var dcb windows.DCB
	dcb.DCBlength = uint32(unsafe.Sizeof(dcb))
	if err := windows.GetCommState(h, &dcb); err != nil {
		return err
	}
	dcb.BaudRate, dcb.ByteSize = baud, 8
	dcb.Parity, dcb.StopBits = windows.NOPARITY, windows.ONESTOPBIT
	// fBinary, DTR and RTS asserted. Don't filter NUL, XON or XOFF.
	dcb.Flags = 1 | windows.DTR_CONTROL_ENABLE | windows.RTS_CONTROL_ENABLE
	if err := windows.SetCommState(h, &dcb); err != nil {
		return err
	}
	// Block until input arrives, then return after a short inter-byte gap.
	return windows.SetCommTimeouts(h, &windows.CommTimeouts{ReadIntervalTimeout: 2})
}

type comPort struct {
	mu      sync.Mutex
	handle  windows.Handle
	pending sync.WaitGroup
}

func (p *comPort) Read(b []byte) (int, error) {
	return p.transfer(b, windows.ReadFile)
}

func (p *comPort) Write(b []byte) (int, error) {
	n, err := p.transfer(b, windows.WriteFile)
	if n != len(b) && err == nil {
		err = io.ErrShortWrite
	}
	return n, err
}

func (p *comPort) transfer(b []byte, start func(windows.Handle, []byte, *uint32, *windows.Overlapped) error) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	event, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(event)
	op := windows.Overlapped{HEvent: event}
	var n uint32
	// Serialize submission with cancellation, but allow a write to finish
	// while a read is pending (e.g. unsolicited RING or remote data).
	p.mu.Lock()
	h := p.handle
	if h == windows.InvalidHandle {
		p.mu.Unlock()
		return 0, os.ErrClosed
	}
	p.pending.Add(1)
	defer p.pending.Done()
	err = start(h, b, &n, &op)
	p.mu.Unlock()
	if err == windows.ERROR_IO_PENDING || err == nil {
		err = windows.GetOverlappedResult(h, &op, &n, true)
	}
	runtime.KeepAlive(b)
	if err == windows.ERROR_OPERATION_ABORTED {
		return 0, os.ErrClosed
	}
	return int(n), err
}

func (p *comPort) Close() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.handle == windows.InvalidHandle {
		return nil
	}
	// CancelIoEx only requests cancellation. Keep the handle and buffers
	// alive until every pending operation has reported completion.
	windows.CancelIoEx(p.handle, nil)
	p.pending.Wait()
	err := windows.CloseHandle(p.handle)
	p.handle = windows.InvalidHandle
	return err
}
