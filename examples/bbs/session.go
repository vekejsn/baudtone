package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"baudtone/stream"
)

const menu = "R [number]  Read latest five or one post\r\n" +
	"P <text>    Post a message (240 characters)\r\n" +
	"W  Who is online   S  Line stats   ?  Help   Q  Quit"

func lineInfo(call *stream.Conn) string {
	s := call.Stats()
	return fmt.Sprintf("%s %d/%d bps TX/RX, %s, V.8: %t, LAPM, V.42bis TX/RX: %t/%t",
		s.Standard, s.TxBitRate, s.RxBitRate, call.AudioCodec(), s.V8,
		s.Link.TxCompression, s.Link.RxCompression)
}

// Accept CR, LF and CRLF from serial terminals. Discard a malformed line
// through its terminator so its suffix cannot become a separate command.
func input(r *bufio.Reader) (string, error) {
	var line []byte
	bad := false
	for {
		c, err := r.ReadByte()
		if err != nil {
			return "", err
		}
		switch c {
		case '\r', '\n':
			if bad {
				return "", nil
			}
			if len(line) > 0 {
				return strings.TrimSpace(string(line)), nil
			}
		case '\b', 127:
			if len(line) > 0 {
				line = line[:len(line)-1]
			}
		default:
			if len(line) >= 256 || c < ' ' || c > '~' {
				bad = true
			} else {
				line = append(line, c)
			}
		}
	}
}

func (b *board) session(ctx context.Context, call *stream.Conn, idle time.Duration) error {
	r := bufio.NewReader(call)
	name := ""
	reply := "\r\nBaudTone BBS\r\n" + lineInfo(call)
	for {
		prompt := "Handle (1-16 letters, digits, - or _): "
		if name != "" {
			prompt = "bbs> "
		}
		if err := call.SetWriteDeadline(time.Now().Add(30 * time.Second)); err != nil {
			return err
		}
		if _, err := io.WriteString(call, reply+"\r\n"+prompt); err != nil {
			return err
		}
		if err := call.SetReadDeadline(time.Now().Add(idle)); err != nil {
			return err
		}
		line, err := input(r)
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return goodbye(ctx, call, "\r\nIdle timeout.")
		}
		if err != nil {
			return err
		}
		if strings.EqualFold(line, "q") || strings.EqualFold(line, "quit") {
			return goodbye(ctx, call, "Goodbye!")
		}
		if name == "" {
			if !b.join(line) {
				reply = "Invalid handle or already online. Choose another."
				continue
			}
			name = line
			defer b.leave(name)
			reply = "Welcome, " + name + "!\r\n" + menu
			continue
		}
		command, arg, _ := strings.Cut(line, " ")
		arg = strings.TrimSpace(arg)
		switch strings.ToLower(command) {
		case "?", "help":
			reply = menu
		case "w", "who":
			reply = b.who()
		case "s", "stats":
			s := call.Stats()
			rtp := call.RTPStats()
			reply = fmt.Sprintf("%s\r\nRetransmissions: %d, bad frames: %d, retrains: %d\r\n"+
				"RTP RX: %d, late: %d, reordered: %d, dropped: %d\r\n"+
				"Missing audio: %.3f ms, jitter: %.3f ms, clock drift: %.1f ppm",
				lineInfo(call), s.Link.Retransmissions, s.Link.BadFrames, s.Retrains,
				rtp.Received, rtp.Late, rtp.Reordered, rtp.Dropped,
				float64(rtp.MissingSamples)/8, float64(rtp.Jitter)/float64(time.Millisecond), rtp.ClockDriftPPM)
		case "r", "read":
			reply = b.read(arg)
		case "p", "post":
			if !validText.MatchString(arg) {
				reply = "Usage: post <1-240 printable ASCII characters>"
				continue
			}
			id, err := b.publish(name, arg)
			if err != nil {
				log.Printf("post: %v", err)
				reply = "Could not save your post."
				continue
			}
			reply = fmt.Sprintf("Posted #%d.", id)
		default:
			reply = "Use printable ASCII. Type ? for help."
		}
	}
}

func goodbye(ctx context.Context, call *stream.Conn, text string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := call.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return err
	}
	if _, err := io.WriteString(call, text+"\r\n"); err != nil {
		return err
	}
	return call.Drain(ctx)
}
