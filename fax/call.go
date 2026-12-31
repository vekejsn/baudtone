package fax

import (
	"context"
	"errors"
	"os"
	"sync"

	bt "baudtone"
)

// Dialer opens an outgoing call with paced 8 kHz audio.
type Dialer interface {
	DialAudio(context.Context, string) (bt.Audio, error)
}

// Listener answers one call with paced 8 kHz audio.
type Listener interface {
	AcceptAudio(context.Context) (bt.Audio, error)
}

// Send loads the TIFF before dialing. The context covers the entire call.
func Send(ctx context.Context, phone Dialer, uri, path string) error {
	return Config{}.Send(ctx, phone, uri, path)
}

// Send loads path before dialing uri and waits for page confirmation.
func (c Config) Send(ctx context.Context, phone Dialer, uri, path string) error {
	s, err := c.load(path)
	if err != nil {
		return err
	}
	a, err := phone.DialAudio(ctx, uri)
	if err != nil {
		return err
	}
	return s.Run(ctx, a)
}

func (c Config) load(path string) (*Session, error) {
	pages, err := ReadTIFF(path)
	if err != nil {
		return nil, err
	}
	return c.NewSender(pages)
}

// Receive answers one call and writes a new TIFF after successful completion.
func Receive(ctx context.Context, phone Listener, path string) error {
	return Config{}.Receive(ctx, phone, path)
}

// Receive reserves a new path before answering. It removes the file on
// failure and returns after writing and closing the TIFF on success.
func (c Config) Receive(ctx context.Context, phone Listener, path string) error {
	return c.receiveFile(path, func(s *Session) error {
		a, err := phone.AcceptAudio(ctx)
		if err != nil {
			return err
		}
		return s.Run(ctx, a)
	})
}

func (c Config) receiveFile(path string, run func(*Session) error) error {
	s, err := c.NewReceiver()
	if err != nil {
		return err
	}
	// Reserve the destination before answering so a missing directory or
	// conflicting filename cannot discard a confirmed document.
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	saved := false
	defer func() {
		if !saved {
			f.Close()
			os.Remove(path)
		}
	}()
	if err = run(s); err != nil {
		return err
	}
	if err = writeTIFF(f, s.Pages()); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	saved = true
	return nil
}

// Run takes ownership of a paced, full-duplex audio provider. Close must
// unblock ReadPCM and WritePCM. The transmitter clocks the T.30 timers
// even when a remote endpoint suppresses RTP packets during silence.
func (s *Session) Run(ctx context.Context, a bt.Audio) error {
	if a.SampleRate() != sampleRate {
		a.Close()
		return bt.ErrConfig
	}
	var mu sync.Mutex
	var once sync.Once
	closeAudio := func() { once.Do(func() { a.Close() }) }
	stop := context.AfterFunc(ctx, closeAudio)
	defer stop()
	readDone := make(chan error, 1)
	go func() {
		var pcm [160]int16
		for {
			if err := a.ReadPCM(ctx, pcm[:]); err != nil {
				readDone <- err
				closeAudio()
				return
			}
			mu.Lock()
			s.Receive(pcm[:])
			mu.Unlock()
		}
	}()
	var pcm [160]int16
	var err error
	for err == nil && ctx.Err() == nil {
		mu.Lock()
		s.Transmit(pcm[:])
		complete := s.Done()
		mu.Unlock()
		if complete {
			break
		}
		err = a.WritePCM(ctx, pcm[:])
	}
	closeAudio()
	rerr := <-readDone
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if s.err != nil {
		return s.err
	}
	// A peer may hang up as soon as the closing flag of DCN arrives.
	if s.state == done || s.sender && s.stats.Pages == len(s.pages) && (s.state == finish || s.after == finish) {
		s.enter(done)
		return nil
	}
	return errors.Join(err, rerr)
}
