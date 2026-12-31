package hayes_test

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"baudtone/hayes"
)

func TestCommandPort(t *testing.T) {
	terminal, client := net.Pipe()
	defer client.Close()
	client.SetDeadline(time.Now().Add(5 * time.Second))
	done := make(chan error, 1)
	go func() { done <- hayes.Run(context.Background(), terminal, hayes.Config{}) }()
	for _, tt := range []struct{ command, reply string }{
		{"at\r", "at\r\r\nOK\r\n"},
		{"ATE0\r\n", "ATE0\r\r\nOK\r\n"},
		{"ATS0=3S12=7V0\r", "0\r"},
		{"ATS0?\r", "\r\n003\r\n0\r"},
		{"A/", "\r\n003\r\n0\r"},
		{"ATS12?\r", "\r\n007\r\n0\r"},
		{"ATS0=256\r", "4\r"},
		{"ATS1=1\r", "4\r"},
		{"ATQ1\rAT\rATQ0V1\r", "\r\nOK\r\n"},
		{"ATx\bI\r", "\r\nBaudTone\r\n\r\nOK\r\n"},
		{"ATA\r", "\r\nNO CARRIER\r\n"},
		{"ATDT1234\r", "\r\nNO DIALTONE\r\n"},
		{"ATZ\r", "\r\nOK\r\n"},
		{"ATS0?\r", "ATS0?\r\r\n000\r\n\r\nOK\r\n"},
	} {
		if _, err := io.WriteString(client, tt.command); err != nil {
			t.Fatal(err)
		}
		out := make([]byte, len(tt.reply))
		n, err := io.ReadFull(client, out)
		if err != nil || string(out) != tt.reply {
			t.Fatalf("%q: got %q, want %q (%v)", tt.command, out[:n], tt.reply, err)
		}
	}
	client.Close()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, io.ErrClosedPipe) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run did not exit after terminal closed")
	}
}
