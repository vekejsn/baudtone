package hayes

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Use a duplex byte pipe to exercise the Windows overlapped I/O and close
// paths on runners without serial hardware. Set BAUDTONE_COM_A and
// BAUDTONE_COM_B to exercise the driver too, with a dedicated null-modem pair.
func comPair(t *testing.T) (io.ReadWriteCloser, io.ReadWriteCloser) {
	t.Helper()
	open := func(name string) io.ReadWriteCloser {
		p, err := OpenCOM(name, 115200)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { p.Close() })
		return p
	}
	a, b := os.Getenv("BAUDTONE_COM_A"), os.Getenv("BAUDTONE_COM_B")
	if a != "" || b != "" {
		return open(a), open(b)
	}
	name := fmt.Sprintf(`\\.\pipe\baudtone-test-%d`, os.Getpid())
	h, err := windows.CreateNamedPipe(windows.StringToUTF16Ptr(name),
		windows.PIPE_ACCESS_DUPLEX|windows.FILE_FLAG_OVERLAPPED,
		windows.PIPE_TYPE_BYTE|windows.PIPE_REJECT_REMOTE_CLIENTS, 1, 4096, 4096, 0, nil)
	if err != nil {
		t.Fatal(err)
	}
	p := &comPort{handle: h}
	t.Cleanup(func() { p.Close() })
	client, err := os.OpenFile(name, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return p, client
}

func TestCOMDuplexAndClose(t *testing.T) {
	port, client := comPair(t)
	want := []byte{0, 0x11, 0x13, 0xff, '\r', '\n'}
	done := make(chan error, 1)
	go func() {
		var got [6]byte
		if _, err := io.ReadFull(port, got[:]); err != nil {
			done <- err
			return
		}
		if !bytes.Equal(got[:], want) {
			done <- fmt.Errorf("received %x, want %x", got, want)
			return
		}
		done <- nil
		_, err := port.Read(got[:])
		done <- err
	}()
	if _, err := port.Write(want); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(want))
	if _, err := io.ReadFull(client, got); err != nil || !bytes.Equal(got, want) {
		t.Fatalf("read %x: %v", got, err)
	}
	if _, err := client.Write(want); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	go port.Close()
	select {
	case err := <-done:
		if !errors.Is(err, os.ErrClosed) {
			t.Fatalf("read after close: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Close did not interrupt the read")
	}
}
