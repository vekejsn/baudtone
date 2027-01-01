package hayes

import (
	"bytes"
	"testing"
)

type ratePort struct {
	bytes.Buffer
	rate int
}

func (p *ratePort) Close() error  { return nil }
func (p *ratePort) LineRate() int { return p.rate }

func TestConnectAfterRetraining(t *testing.T) {
	terminal, line := &ratePort{}, &ratePort{rate: 14400}
	m := modem{terminal: terminal, call: &Call{ReadWriteCloser: line, Rate: 14400}}
	m.defaults()
	m.echo, m.guard = false, 0
	m.resume()
	if got := terminal.String(); got != "\r\nCONNECT 14400\r\n" {
		t.Fatal(got)
	}
	for _, tt := range []struct {
		rate      int
		cmd, want string
	}{
		{12000, "ATO", "\r\nCONNECT 12000\r\n"},
		{9600, "ATV0O", "12\r"},
		{7200, "ATO", "13\r"},
		{4800, "ATO", "11\r"},
		{4800, "ATX0O", "1\r"},
		{4800, "ATV1O", "\r\nCONNECT\r\n"},
	} {
		m.input([]byte("+++"))
		terminal.Reset()
		line.rate = tt.rate
		m.input([]byte(tt.cmd + "\r"))
		if got := terminal.String(); got != tt.want {
			t.Fatalf("%s at %d: got %q, want %q", tt.cmd, tt.rate, got, tt.want)
		}
	}
}
