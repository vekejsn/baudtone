// Package wav reads and writes mono signed 16-bit PCM RIFF/WAVE files.
package wav

import (
	"encoding/binary"
	"errors"
	"io"
)

var ErrFormat = errors.New("wav: expected mono 16-bit PCM RIFF/WAVE")
var le = binary.LittleEndian

type Reader struct {
	SampleRate int
	r          io.Reader
	remaining  int64
}

func NewReader(r io.Reader) (*Reader, error) {
	var h [16]byte
	if _, err := io.ReadFull(r, h[:12]); err != nil {
		return nil, err
	}
	if string(h[:4]) != "RIFF" || string(h[8:12]) != "WAVE" {
		return nil, ErrFormat
	}
	r = io.LimitReader(r, int64(le.Uint32(h[4:]))-4)
	rate := 0
	for {
		if _, err := io.ReadFull(r, h[:8]); err != nil {
			return nil, err
		}
		n := int64(le.Uint32(h[4:]))
		switch string(h[:4]) {
		case "fmt ":
			if n < 16 {
				return nil, ErrFormat
			}
			if _, err := io.ReadFull(r, h[:]); err != nil {
				return nil, err
			}
			rate = int(le.Uint32(h[4:]))
			if le.Uint16(h[:]) != 1 || le.Uint16(h[2:]) != 1 || le.Uint16(h[14:]) != 16 || rate <= 0 {
				return nil, ErrFormat
			}
			n -= 16
		case "data":
			if rate == 0 || n%2 != 0 {
				return nil, ErrFormat
			}
			return &Reader{SampleRate: rate, r: r, remaining: n / 2}, nil
		}
		if _, err := io.CopyN(io.Discard, r, n+n%2); err != nil {
			return nil, err
		}
	}
}

func (r *Reader) ReadPCM(p []int16) (int, error) {
	if r.remaining == 0 {
		return 0, io.EOF
	}
	n := int(min(int64(len(p)), r.remaining))
	if err := binary.Read(r.r, le, p[:n]); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return 0, err
	}
	r.remaining -= int64(n)
	return n, nil
}

// Writer back-patches RIFF lengths in Close. It does not own the underlying file.
type Writer struct {
	w    io.WriteSeeker
	size uint32
}

func NewWriter(w io.WriteSeeker, rate int) (*Writer, error) {
	if rate <= 0 || rate > 192000 {
		return nil, ErrFormat
	}
	var h [44]byte
	copy(h[:], "RIFF")
	copy(h[8:], "WAVEfmt ")
	le.PutUint32(h[16:], 16)
	le.PutUint16(h[20:], 1)
	le.PutUint16(h[22:], 1)
	le.PutUint32(h[24:], uint32(rate))
	le.PutUint32(h[28:], uint32(rate*2))
	le.PutUint16(h[32:], 2)
	le.PutUint16(h[34:], 16)
	copy(h[36:], "data")
	if _, err := w.Write(h[:]); err != nil {
		return nil, err
	}
	return &Writer{w: w}, nil
}
func (w *Writer) WritePCM(p []int16) error {
	if uint64(w.size)+2*uint64(len(p))+36 > 1<<32-1 {
		return ErrFormat
	}
	if err := binary.Write(w.w, le, p); err != nil {
		return err
	}
	w.size += uint32(len(p) * 2)
	return nil
}
func (w *Writer) Close() error {
	if _, err := w.w.Seek(4, io.SeekStart); err != nil {
		return err
	}
	if err := binary.Write(w.w, le, w.size+36); err != nil {
		return err
	}
	if _, err := w.w.Seek(40, io.SeekStart); err != nil {
		return err
	}
	if err := binary.Write(w.w, le, w.size); err != nil {
		return err
	}
	_, err := w.w.Seek(0, io.SeekEnd)
	return err
}
