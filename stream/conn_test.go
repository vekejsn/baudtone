package stream_test

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/stream"
)

type blocked struct{ closed chan struct{} }

func (*blocked) SampleRate() int { return 8000 }
func (b *blocked) ReadPCM(ctx context.Context, _ []int16) error {
	select {
	case <-b.closed:
		return net.ErrClosed
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (b *blocked) WritePCM(ctx context.Context, p []int16) error { return b.ReadPCM(ctx, p) }
func (b *blocked) Close() error                                  { close(b.closed); return nil }

type recording struct {
	*blocked
	pcm []int16
}

func (r *recording) ReadPCM(_ context.Context, dst []int16) error {
	if len(r.pcm) == 0 {
		return io.EOF
	}
	r.pcm = r.pcm[copy(dst, r.pcm):]
	return nil
}

func TestReadAfterRemoteHangup(t *testing.T) {
	tx, err := bt.New(bt.Config{Standard: bt.V21})
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	rx, err := bt.New(bt.Config{Standard: bt.V21, Role: bt.Answer})
	if err != nil {
		t.Fatal(err)
	}
	audio := &recording{&blocked{closed: make(chan struct{})}, make([]int16, 8000)}
	if _, err := tx.Write([]byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := tx.Transmit(audio.pcm); err != nil {
		t.Fatal(err)
	}
	c := stream.New(rx, audio)
	defer c.Close()
	if err := c.Run(context.Background()); err != io.EOF {
		t.Fatal(err)
	}
	var buf [4]byte
	for _, want := range []string{"hell", "o"} {
		n, err := c.Read(buf[:])
		if err != nil || string(buf[:n]) != want {
			t.Fatalf("read %q, %v; want %q", buf[:n], err, want)
		}
	}
	if n, err := c.Read(buf[:]); n != 0 || err != io.EOF {
		t.Fatalf("after last byte: %d, %v", n, err)
	}
}

type fullQueue struct {
	bt.Modem
	full chan struct{}
}

func (m fullQueue) Write(p []byte) (int, error) {
	n, err := m.Modem.Write(p)
	if err == bt.ErrFull {
		select {
		case m.full <- struct{}{}:
		default:
		}
	}
	return n, err
}

func TestDrainBehindBlockedWrite(t *testing.T) {
	m, err := bt.New(bt.Config{Standard: bt.V21, BufferSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	full := make(chan struct{}, 1)
	c := stream.New(fullQueue{m, full}, &blocked{closed: make(chan struct{})})
	defer c.Close()
	stopped := make(chan error, 1)
	go func() { stopped <- c.Run(context.Background()) }()
	written := make(chan error, 1)
	go func() { _, err := c.Write([]byte("ab")); written <- err }()
	select {
	case <-full:
	case <-time.After(time.Second):
		t.Fatal("write did not fill the queue")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	drained := make(chan error, 1)
	go func() { drained <- c.Drain(ctx) }()
	select {
	case err := <-drained:
		if err != context.DeadlineExceeded {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Drain blocked behind Write past its deadline")
	}
	c.Close()
	if err := <-written; err != net.ErrClosed {
		t.Fatal(err)
	}
	<-stopped
}

type observedDrain struct {
	bt.Modem
	entered chan struct{}
}

func (m observedDrain) TxIdle() bool {
	select {
	case m.entered <- struct{}{}:
	default:
	}
	return m.Modem.TxIdle()
}

func TestWriteDeadlineBehindDrain(t *testing.T) {
	m, err := bt.New(bt.Config{Standard: bt.V21})
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{}, 1)
	c := stream.New(observedDrain{m, entered}, &blocked{closed: make(chan struct{})})
	defer c.Close()
	if _, err := c.Write([]byte("queued")); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drained := make(chan error, 1)
	go func() { drained <- c.Drain(ctx) }()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("Drain did not acquire the writer")
	}

	writes := make(chan error, 2)
	for range cap(writes) {
		go func() { _, err := c.Write([]byte("x")); writes <- err }()
	}
	if err := c.SetWriteDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	for range cap(writes) {
		select {
		case err := <-writes:
			if !errors.Is(err, os.ErrDeadlineExceeded) {
				t.Fatalf("queued write: %v", err)
			}
		case <-time.After(time.Second):
			t.Fatal("Write blocked behind Drain past its deadline")
		}
	}
	cancel()
	if err := <-drained; !errors.Is(err, context.Canceled) {
		t.Fatalf("Drain should use its own context: %v", err)
	}
	if err := c.SetWriteDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Write([]byte("resumed")); err != nil {
		t.Fatal(err)
	}
}

func TestBlockedIO(t *testing.T) {
	m, err := bt.New(bt.Config{Standard: bt.V21, BufferSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	c := stream.New(m, &blocked{closed: make(chan struct{})})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	stopped := make(chan error, 1)
	go func() { stopped <- c.Run(ctx) }()
	defer c.Close()
	if err := c.SetWriteDeadline(time.Now().Add(20 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	n, err := c.Write([]byte("ab"))
	if !errors.Is(err, os.ErrDeadlineExceeded) || n != 1 {
		t.Fatal(n, err)
	}
	reads := make(chan error, 1)
	go func() { _, err := c.Read(make([]byte, 1)); reads <- err }()
	c.SetReadDeadline(time.Now())
	if err := <-reads; !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal(err)
	}
	c.Close()
	select {
	case err := <-stopped:
		if !errors.Is(err, net.ErrClosed) {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("Run did not exit")
	}
}
