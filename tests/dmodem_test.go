//go:build dmodem && unix

package tests

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	bt "baudtone"
	"baudtone/dsp"
)

func TestDModem(t *testing.T) {
	for _, tc := range []struct {
		standard bt.Standard
		mode     string
		rate     int
		echo     bool
	}{
		{bt.V22bis, "V22B", 2400, false},
		{bt.V32, "V32", 9600, false},
		{bt.V32At4800, "V32", 4800, false},
		{bt.V32, "V32", 9600, true},
		{bt.V32bis, "V32B", 14400, false},
		{bt.V32bisAt12000, "V32B", 12000, false},
		{bt.V32bisAt9600, "V32B", 9600, false},
		{bt.V32bisAt7200, "V32B", 7200, false},
		{bt.V32bisAt4800, "V32B", 4800, false},
		{bt.V32bis, "V32B", 14400, true},
		{bt.V32bis, "V32", 9600, false},
		{bt.V32, "V32B", 9600, false},
	} {
		name := tc.standard.String()
		if tc.mode == "V32" && tc.standard == bt.V32bis || tc.mode == "V32B" && tc.standard == bt.V32 {
			name += "-fallback"
		}
		if tc.echo {
			name += "-echo"
		}
		for role, peer := range []string{"answer", "dial"} {
			t.Run(name+"/peer-"+peer, func(t *testing.T) {
				call(t, bt.Config{Standard: tc.standard, Role: bt.Role(role)}, peer, tc.mode, tc.rate, tc.echo)
			})
		}
	}
}

// cpppeer exchanges 20 ms of signed little-endian PCM per transaction.
// Its separate serial socket carries the command echo followed by user bytes.
func call(t *testing.T, cfg bt.Config, role, mode string, rate int, echo bool) {
	cfg.Training.AnswerTone = 3300 * time.Millisecond
	cfg.Training.AnswerDelay = 500 * time.Millisecond
	m, err := bt.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(fds[0])
	child := os.NewFile(uintptr(fds[1]), "DTE")
	defer child.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	exe := os.Getenv("DMODEM_CPPPEER")
	if exe == "" {
		exe = "dmodem-cpppeer"
	}
	init := "X1+MS=" + mode + `\N0`
	cmd := exec.CommandContext(ctx, exe, "-v", "-i", init, role)
	cmd.ExtraFiles = []*os.File{child}
	var log bytes.Buffer
	cmd.Stderr = &log
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
		if !strings.Contains(log.String(), fmt.Sprintf(" NONE NONE %d %d\n", rate, rate)) {
			t.Error("peer did not confirm expected connection")
		}
		if t.Failed() {
			t.Log(log.String(), m.Stats())
		}
	}()
	tx, rx := make([]byte, 512), make([]byte, 512)
	for i := range tx {
		tx[i], rx[i] = byte(i), byte(255-i)
	}
	var pcm, local, previous [160]int16
	var buf [8192]byte
	var got []byte
	online, drained := 0, 0
	for block := 0; block < 1250; block++ {
		if err := m.Transmit(local[:]); err != nil {
			t.Fatal(err)
		}
		if err := binary.Write(in, binary.LittleEndian, &local); err != nil {
			t.Fatal(err)
		}
		if err := binary.Read(out, binary.LittleEndian, &pcm); err != nil {
			t.Fatal(err)
		}
		if echo {
			// Return half the local waveform to BaudTone after 20 ms.
			for i := range pcm {
				pcm[i] = dsp.Clip(float64(pcm[i]) + .5*float64(previous[i]))
			}
			previous = local
		}
		if err := m.Receive(pcm[:]); err != nil {
			t.Fatal(err)
		}
		n, _, err := syscall.Recvfrom(fds[0], buf[:], syscall.MSG_DONTWAIT)
		if err == nil {
			got = append(got, buf[:n]...)
		} else if err != syscall.EAGAIN {
			t.Fatal(err)
		}
		if m.Carrier() {
			online++
		}
		// During setup a DTE byte aborts a D-Modem call. Allow the peer
		// another half second to complete its own carrier qualification.
		if online == 26 {
			if _, err := m.Write(tx); err != nil {
				t.Fatal(err)
			}
			if n, err := syscall.Write(fds[0], rx); err != nil || n != len(rx) {
				t.Fatalf("DTE write %d: %v", n, err)
			}
		}
		if m.Stats().RxBytes >= uint64(len(rx)) && m.TxIdle() {
			// Allow both receivers to drain their filters and serial queues.
			drained++
			if drained == 10 {
				break
			}
		}
	}
	n, err := m.ReadAvailable(buf[:])
	if err != nil || !bytes.Equal(buf[:n], rx) || m.Stats().RxBitRate != rate || m.Stats().FramingErrors != 0 {
		t.Errorf("BaudTone received %d bytes: %x... (%v)", n, buf[:min(n, 32)], err)
	}
	if !bytes.Equal(got, append([]byte("ATE0Q1"+init+"\r"), tx...)) {
		t.Errorf("peer received %d bytes: %x...", len(got), got[:min(len(got), 48)])
	}
}
