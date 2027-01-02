package sip

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/emiago/diago"
	"github.com/emiago/diago/media"

	bt "baudtone"
	"baudtone/stream"
)

const samplesPerPacket = 160 // 20 ms at 8 kHz, independent of payload size

type audioFormat struct {
	media.Codec
	packetCodec
}

type audio struct {
	dialog    diago.DialogSession
	closed    chan struct{}
	closeOnce sync.Once
	closeErr  error
	reader    io.Reader
	writer    io.Writer
	props     diago.MediaProps
	phone     *Phone
	format    atomic.Pointer[audioFormat]
	offer     sync.Mutex
	acks      sync.Map // accepted re-INVITE CSeq -> chan struct{}
	local     *media.MediaSession
	queue     *playout
	detector  *lineDetector
	clock     *time.Ticker
	sent      atomic.Uint64
	rx        []byte
	decoded   []int16
	remaining []int16
	tx        [2 * samplesPerPacket]byte // L16 uses two bytes per sample
	events    *telephoneEvents
}

func newAudio(d diago.DialogSession) *audio { return &audio{dialog: d, closed: make(chan struct{})} }
func (a *audio) openRTP() error {
	var err error
	a.rx = make([]byte, media.RTPBufSize)
	common := a.dialog.Media().MediaSession().CommonCodecs()
	if _, ok := media.CodecAudioFromList(common); !ok {
		return bt.ErrMode
	}
	if codec, ok := telephoneCodec(common); ok {
		a.events = newTelephoneEvents(codec.PayloadType)
	}
	a.reader, err = a.dialog.Media().AudioReader(diago.WithAudioReaderMediaProps(&a.props))
	if err != nil {
		return err
	}
	a.writer, err = a.dialog.Media().AudioWriter()
	return err
}

func (a *audio) open(p *Phone) error {
	if err := a.openRTP(); err != nil {
		return err
	}
	a.phone = p
	a.queue = &playout{delay: p.cfg.JitterBuffer, ready: make(chan struct{}, 1)}
	a.decoded = make([]int16, 0, 320)
	if err := a.setFormat(a.props.Codec); err != nil {
		return err
	}
	if p.cfg.AutoG711 {
		a.detector = newLineDetector()
	}
	d := a.dialog.Media()
	session := d.MediaSession()
	// Diago consults Codecs for the first RTP packet on each SSRC. Include
	// every local payload we can switch to before starting either pump.
	session.Codecs = append(append([]media.Codec(nil), session.Codecs...), p.codecs...)
	a.local = session.Fork()
	d.RTPPacketWriter.ClockDisable()
	a.clock = time.NewTicker(20 * time.Millisecond)
	p.calls.Store(a.dialog.Id(), a)
	go a.receive()
	return nil
}

func (a *audio) setFormat(c media.Codec) error {
	prev := a.format.Load()
	if prev != nil && prev.Codec == c {
		return nil
	}
	codec, err := newPacketCodec(c.Name)
	if err != nil {
		return err
	}
	a.format.Store(&audioFormat{c, codec})
	if prev != nil {
		a.queue.mu.Lock()
		a.queue.stats.CodecChanges++
		a.queue.mu.Unlock()
	}
	return nil
}

func (a *audio) AudioCodec() string { return a.format.Load().Name }
func (a *audio) RTPStats() stream.RTPStats {
	a.queue.mu.Lock()
	defer a.queue.mu.Unlock()
	stats := a.queue.stats
	stats.Sent = a.sent.Load()
	return stats
}

func (a *audio) receive() {
	q := a.queue
	for {
		n, err := a.reader.Read(a.rx)
		if err != nil {
			q.mu.Lock()
			q.err = err
			q.mu.Unlock()
			q.wake()
			return
		}
		if n == 0 {
			continue
		}
		h := a.dialog.Media().RTPPacketReader.PacketHeader
		if a.events != nil && h.PayloadType == a.events.pt {
			a.events.receive(h.SSRC, h.Timestamp, a.rx[:n])
			continue
		}
		f := a.format.Load()
		if h.PayloadType == f.PayloadType {
			q.push(time.Now(), h.SSRC, h.Timestamp, f, a.rx[:n])
		}
	}
}

// Modem calls are watched by stream.Conn.Run. Other media paths must also
// release blocked RTP reads and the incoming handler on remote hangup.
func (a *audio) watch(p *Phone) {
	go func() {
		select {
		case <-a.closed:
			return
		case <-p.ctx.Done():
		case <-a.dialog.Context().Done():
		}
		a.Close()
	}()
}
func (a *audio) SampleRate() int      { return 8000 }
func (a *audio) LocalAddr() net.Addr  { v, _ := net.ResolveUDPAddr("udp", a.props.Laddr); return v }
func (a *audio) RemoteAddr() net.Addr { v, _ := net.ResolveUDPAddr("udp", a.props.Raddr); return v }
func (a *audio) ReadPCM(ctx context.Context, pcm []int16) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for len(pcm) > 0 {
		if len(a.remaining) == 0 {
			block, err := a.queue.read(ctx, a.decoded)
			if err != nil {
				return err
			}
			a.decoded, a.remaining = block, block
			if a.detector != nil && a.detector.detect(block) {
				a.detector = nil
				go a.switchToG711()
			}
		}
		n := copy(pcm, a.remaining)
		pcm = pcm[n:]
		a.remaining = a.remaining[n:]
	}
	return ctx.Err()
}
func (a *audio) WritePCM(ctx context.Context, pcm []int16) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(pcm) != samplesPerPacket {
		return bt.ErrConfig
	}
	if a.events != nil {
		if err := a.events.tick(a.dialog.Media().RTPPacketWriter); err != nil {
			return err
		}
	}
	f := a.format.Load()
	packet, err := f.encode(a.tx[:0], pcm)
	if err != nil {
		return err
	}
	n, err := a.dialog.Media().RTPPacketWriter.WriteSamples(packet, samplesPerPacket, a.sent.Load() == 0, f.PayloadType)
	if err != nil {
		return err
	}
	if n != len(packet) {
		return io.ErrShortWrite
	}
	a.sent.Add(1)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-a.closed:
		return net.ErrClosed
	case <-a.clock.C:
		return nil
	}
}
func (a *audio) Close() error {
	a.closeOnce.Do(func() { a.closeErr = a.hangup() })
	return a.closeErr
}

func (a *audio) hangup() error {
	defer close(a.closed)
	if a.clock != nil {
		a.phone.calls.Delete(a.dialog.Id())
		a.clock.Stop()
	}
	var err error
	if a.dialog.Context().Err() == nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		err = a.dialog.Hangup(ctx)
	}
	return errors.Join(err, a.dialog.Close())
}
