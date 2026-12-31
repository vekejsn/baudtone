//go:build cgo

// Build with -buildmode=c-shared or -buildmode=c-archive.
package main

/*
#cgo CFLAGS: -I${SRCDIR}/../../include
#define BT_IMPLEMENTATION
#include "baudtone.h"
*/
import "C"

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"sync"
	"time"
	"unsafe"

	bt "baudtone"
	"baudtone/dtmf"
	"baudtone/fax"
	"baudtone/serial"
	"baudtone/sip"
	"baudtone/stream"
)

func main() {}

var handles = struct {
	sync.RWMutex
	last  C.bt_handle_t
	items map[C.bt_handle_t]io.Closer
}{items: make(map[C.bt_handle_t]io.Closer)}

func store(item io.Closer) C.bt_handle_t {
	handles.Lock()
	defer handles.Unlock()
	handles.last++
	handles.items[handles.last] = item
	return handles.last
}
func get[T any](h C.bt_handle_t) T {
	handles.RLock()
	defer handles.RUnlock()
	v, _ := handles.items[h].(T)
	return v
}
func lookup(h C.bt_handle_t) bt.Modem { return get[bt.Modem](h) }
func status(err error) C.int32_t {
	switch {
	case err == nil:
		return C.BT_OK
	case errors.Is(err, bt.ErrClosed):
		return C.BT_BAD_HANDLE
	case errors.Is(err, bt.ErrDisconnected):
		return C.BT_NO_CARRIER
	case errors.Is(err, bt.ErrTimeout), errors.Is(err, fax.ErrTimeout),
		errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded):
		return C.BT_TIMEOUT
	case errors.Is(err, bt.ErrFull):
		return C.BT_FULL
	case errors.Is(err, bt.ErrMode):
		return C.BT_WRONG_MODE
	case errors.Is(err, bt.ErrConfig), errors.Is(err, fax.ErrDocument):
		return C.BT_INVALID
	default:
		return C.BT_IO
	}
}

//export bt_abi_version
func bt_abi_version() C.uint32_t { return C.BT_ABI_VERSION }

//export bt_default_config
func bt_default_config() C.bt_config_t {
	return C.bt_config_t{abi: C.BT_ABI_VERSION, standard: C.BT_V21, sample_rate: 8000, data_bits: 8, stop_bits: 1, tx_level_dbm0: -14, threshold_dbm0: -42, lead_ms: 100}
}

func ms(x C.uint32_t) time.Duration { return time.Duration(x) * time.Millisecond }

func config(c *C.bt_config_t) (bt.Config, error) {
	if c == nil || c.abi != C.BT_ABI_VERSION || c.standard > 255 || c.role > 1 || c.parity > 2 || c.data_bits > 8 || c.stop_bits > 2 ||
		c.reverse_channels > 1 || c.raw_bits > 1 || c.wait_carrier > 1 || c.immediate > 1 {
		return bt.Config{}, bt.ErrConfig
	}
	return bt.Config{Standard: bt.Standard(c.standard), Role: bt.Role(c.role), SampleRate: int(c.sample_rate),
		Serial:   serial.Config{DataBits: int(c.data_bits), Parity: serial.Parity(c.parity), StopBits: int(c.stop_bits)},
		Training: bt.TrainingConfig{WaitCarrier: c.wait_carrier != 0, Immediate: c.immediate != 0, Lead: ms(c.lead_ms), Timeout: ms(c.timeout_ms), AnswerDelay: ms(c.delay_ms), AnswerTone: ms(c.answer_tone_ms)},
		Carrier:  bt.CarrierConfig{ThresholdDBm0: float64(c.threshold_dbm0)}, TxLevelDBm0: float64(c.tx_level_dbm0),
		RawBits: c.raw_bits != 0, ReverseChannels: c.reverse_channels != 0}, nil
}

//export bt_create
func bt_create(c *C.bt_config_t, out *C.bt_handle_t) C.int32_t {
	return create(c, out, false, 0)
}

//export bt_create_link
func bt_create_link(c *C.bt_config_t, link C.uint32_t, out *C.bt_handle_t) C.int32_t {
	return create(c, out, false, link)
}

//export bt_create_simplex
func bt_create_simplex(c *C.bt_config_t, out *C.bt_handle_t) C.int32_t {
	return create(c, out, true, 0)
}

func create(c *C.bt_config_t, out *C.bt_handle_t, simplex bool, link C.uint32_t) C.int32_t {
	cfg, err := config(c)
	if out == nil || err != nil || link > C.BT_V42BIS {
		return C.BT_INVALID
	}
	cfg.Link = bt.LinkMode(link)
	if simplex {
		cfg.Training.BypassHandshake = true
		cfg.Training.WaitCarrier = false
	}
	m, err := bt.New(cfg)
	if err != nil {
		return status(err)
	}
	*out = store(m)
	return 0
}

//export bt_phone_create
func bt_phone_create(ip *C.char, port C.uint16_t, user, password *C.char, mulaw C.uint32_t, out *C.bt_handle_t) C.int32_t {
	if out == nil || mulaw > 1 {
		return C.BT_INVALID
	}
	return createPhone(ip, port, user, password, sip.Config{MuLaw: mulaw == 1}, out)
}

//export bt_phone_create_codecs
func bt_phone_create_codecs(ip *C.char, port C.uint16_t, user, password, codecs *C.char, out *C.bt_handle_t) C.int32_t {
	if out == nil || codecs == nil {
		return C.BT_INVALID
	}
	return createPhone(ip, port, user, password, sip.Config{Codecs: strings.Split(C.GoString(codecs), ",")}, out)
}

func createPhone(ip *C.char, port C.uint16_t, user, password *C.char, cfg sip.Config, out *C.bt_handle_t) C.int32_t {
	cfg.BindHost, cfg.BindPort = C.GoString(ip), int(port)
	cfg.Username, cfg.Password = C.GoString(user), C.GoString(password)
	p, err := sip.New(cfg)
	if err != nil {
		return status(err)
	}
	*out = store(p)
	return 0
}

//export bt_call_codec
func bt_call_codec(h C.bt_handle_t, dst *C.char, capacity C.int32_t) C.int32_t {
	c := get[*stream.Conn](h)
	if c == nil {
		return C.BT_BAD_HANDLE
	}
	name := c.AudioCodec()
	if dst == nil || int(capacity) <= len(name) {
		return C.BT_INVALID
	}
	buf := unsafe.Slice((*byte)(unsafe.Pointer(dst)), len(name)+1)
	copy(buf, name)
	buf[len(name)] = 0
	return C.BT_OK
}

func call(h C.bt_handle_t, uri *C.char, c *C.bt_config_t, link, timeout C.uint32_t, out *C.bt_handle_t) C.int32_t {
	p := get[*sip.Phone](h)
	if p == nil {
		return C.BT_BAD_HANDLE
	}
	cfg, err := config(c)
	if out == nil || err != nil || link > C.BT_V42BIS {
		return C.BT_INVALID
	}
	cfg.Link = bt.LinkMode(link)
	ctx, cancel := callContext(timeout)
	defer cancel()
	var conn *stream.Conn
	if uri == nil {
		conn, err = p.Accept(ctx, cfg)
	} else {
		conn, err = p.Dial(ctx, C.GoString(uri), cfg)
	}
	if err != nil {
		return status(err)
	}
	*out = store(conn)
	return 0
}

//export bt_accept
func bt_accept(h C.bt_handle_t, c *C.bt_config_t, timeout C.uint32_t, out *C.bt_handle_t) C.int32_t {
	return call(h, nil, c, 0, timeout, out)
}

//export bt_accept_link
func bt_accept_link(h C.bt_handle_t, c *C.bt_config_t, link, timeout C.uint32_t, out *C.bt_handle_t) C.int32_t {
	return call(h, nil, c, link, timeout, out)
}

//export bt_dial
func bt_dial(h C.bt_handle_t, uri *C.char, c *C.bt_config_t, timeout C.uint32_t, out *C.bt_handle_t) C.int32_t {
	return bt_dial_link(h, uri, c, 0, timeout, out)
}

//export bt_dial_link
func bt_dial_link(h C.bt_handle_t, uri *C.char, c *C.bt_config_t, link, timeout C.uint32_t, out *C.bt_handle_t) C.int32_t {
	if uri == nil {
		return C.BT_INVALID
	}
	return call(h, uri, c, link, timeout, out)
}

func callContext(timeout C.uint32_t) (context.Context, context.CancelFunc) {
	if timeout == 0 {
		return context.WithCancel(context.Background())
	}
	return context.WithTimeout(context.Background(), ms(timeout))
}

//export bt_fax_send
func bt_fax_send(h C.bt_handle_t, uri, path *C.char, timeout C.uint32_t) C.int32_t {
	return sendFax(h, uri, path, timeout, false)
}

//export bt_fax_send_t38
func bt_fax_send_t38(h C.bt_handle_t, uri, path *C.char, timeout C.uint32_t) C.int32_t {
	return sendFax(h, uri, path, timeout, true)
}

func sendFax(h C.bt_handle_t, uri, path *C.char, timeout C.uint32_t, relay bool) C.int32_t {
	p := get[*sip.Phone](h)
	if p == nil {
		return C.BT_BAD_HANDLE
	}
	if uri == nil || path == nil {
		return C.BT_INVALID
	}
	ctx, cancel := callContext(timeout)
	defer cancel()
	if relay {
		return status(fax.SendT38(ctx, p, C.GoString(uri), C.GoString(path)))
	}
	return status(fax.Send(ctx, p, C.GoString(uri), C.GoString(path)))
}

//export bt_fax_receive
func bt_fax_receive(h C.bt_handle_t, path *C.char, timeout C.uint32_t) C.int32_t {
	return receiveFax(h, path, timeout, false)
}

//export bt_fax_receive_t38
func bt_fax_receive_t38(h C.bt_handle_t, path *C.char, timeout C.uint32_t) C.int32_t {
	return receiveFax(h, path, timeout, true)
}

func receiveFax(h C.bt_handle_t, path *C.char, timeout C.uint32_t, relay bool) C.int32_t {
	p := get[*sip.Phone](h)
	if p == nil {
		return C.BT_BAD_HANDLE
	}
	if path == nil {
		return C.BT_INVALID
	}
	ctx, cancel := callContext(timeout)
	defer cancel()
	if relay {
		return status(fax.ReceiveT38(ctx, p, C.GoString(path)))
	}
	return status(fax.Receive(ctx, p, C.GoString(path)))
}

//export bt_call_send_dtmf
func bt_call_send_dtmf(h C.bt_handle_t, keys *C.char, n C.int32_t, timeout C.uint32_t) C.int32_t {
	conn := get[*stream.Conn](h)
	if conn == nil {
		return C.BT_BAD_HANDLE
	}
	if keys == nil || n < 1 || n > 256 {
		return C.BT_INVALID
	}
	ctx, cancel := callContext(timeout)
	defer cancel()
	return status(conn.SendDTMF(ctx, C.GoStringN(keys, C.int(n))))
}

//export bt_call_read_dtmf
func bt_call_read_dtmf(h C.bt_handle_t, timeout C.uint32_t) C.int32_t {
	conn := get[*stream.Conn](h)
	if conn == nil {
		return C.BT_BAD_HANDLE
	}
	ctx, cancel := callContext(timeout)
	defer cancel()
	b, err := conn.ReadDTMF(ctx)
	if err != nil {
		return status(err)
	}
	return C.int32_t(b)
}

//export bt_call_drain
func bt_call_drain(h C.bt_handle_t, timeout C.uint32_t) C.int32_t {
	conn := get[*stream.Conn](h)
	if conn == nil {
		return C.BT_BAD_HANDLE
	}
	ctx, cancel := callContext(timeout)
	defer cancel()
	return status(conn.Drain(ctx))
}

//export bt_call_deadline
func bt_call_deadline(h C.bt_handle_t, timeout C.uint32_t) C.int32_t {
	conn := get[*stream.Conn](h)
	if conn == nil {
		return C.BT_BAD_HANDLE
	}
	var t time.Time
	if timeout != 0 {
		t = time.Now().Add(ms(timeout))
	}
	return status(conn.SetDeadline(t))
}

func callTransfer(h C.bt_handle_t, p *C.uint8_t, n C.int32_t, fn func(*stream.Conn, []byte) (int, error)) C.int32_t {
	conn := get[*stream.Conn](h)
	if conn == nil {
		return C.BT_BAD_HANDLE
	}
	if n < 0 || (n > 0 && p == nil) {
		return C.BT_INVALID
	}
	size, err := fn(conn, unsafe.Slice((*byte)(unsafe.Pointer(p)), n))
	if size != 0 || errors.Is(err, io.EOF) {
		return C.int32_t(size)
	}
	return status(err)
}

//export bt_call_read
func bt_call_read(h C.bt_handle_t, p *C.uint8_t, n C.int32_t) C.int32_t {
	return callTransfer(h, p, n, (*stream.Conn).Read)
}

//export bt_call_write
func bt_call_write(h C.bt_handle_t, p *C.uint8_t, n C.int32_t) C.int32_t {
	return callTransfer(h, p, n, (*stream.Conn).Write)
}

//export bt_destroy
func bt_destroy(h C.bt_handle_t) C.int32_t {
	handles.Lock()
	m := handles.items[h]
	delete(handles.items, h)
	handles.Unlock()
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	return status(m.Close())
}

//export bt_reset
func bt_reset(h C.bt_handle_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	return status(m.Reset())
}

//export bt_start
func bt_start(h C.bt_handle_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	return status(m.Start())
}

//export bt_hangup
func bt_hangup(h C.bt_handle_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	return status(m.Hangup())
}

//export bt_state
func bt_state(h C.bt_handle_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	return C.int32_t(m.State())
}

//export bt_carrier
func bt_carrier(h C.bt_handle_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	if m.Carrier() {
		return 1
	}
	return 0
}

type statistics interface{ Stats() bt.Stats }

//export bt_link_stats
func bt_link_stats(h C.bt_handle_t, out *C.bt_link_stats_t) C.int32_t {
	m := get[statistics](h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	if out == nil {
		return C.BT_INVALID
	}
	s := m.Stats().Link
	*out = C.bt_link_stats_t{
		tx_frames: C.uint64_t(s.TxFrames), rx_frames: C.uint64_t(s.RxFrames),
		bad_frames: C.uint64_t(s.BadFrames), retransmissions: C.uint64_t(s.Retransmissions),
		tx_octets: C.uint64_t(s.TxOctets), rx_octets: C.uint64_t(s.RxOctets),
	}
	if s.TxCompression {
		out.tx_compression = 1
	}
	if s.RxCompression {
		out.rx_compression = 1
	}
	return 0
}

//export bt_tx_bit_rate
func bt_tx_bit_rate(h C.bt_handle_t) C.int32_t {
	m := get[statistics](h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	return C.int32_t(m.Stats().TxBitRate)
}

//export bt_rx_bit_rate
func bt_rx_bit_rate(h C.bt_handle_t) C.int32_t {
	m := get[statistics](h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	return C.int32_t(m.Stats().RxBitRate)
}

//export bt_receive
func bt_receive(h C.bt_handle_t, p *C.int16_t, n C.int32_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	if n < 0 || (n > 0 && p == nil) {
		return C.BT_INVALID
	}
	return status(m.Receive(unsafe.Slice((*int16)(unsafe.Pointer(p)), n)))
}

//export bt_transmit
func bt_transmit(h C.bt_handle_t, p *C.int16_t, n C.int32_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	if n < 0 || (n > 0 && p == nil) {
		return C.BT_INVALID
	}
	return status(m.Transmit(unsafe.Slice((*int16)(unsafe.Pointer(p)), n)))
}

func transfer(h C.bt_handle_t, p *C.uint8_t, n C.int32_t, fn func(bt.Modem, []byte) (int, error)) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	if n < 0 || (n > 0 && p == nil) {
		return C.BT_INVALID
	}
	size, err := fn(m, unsafe.Slice((*byte)(unsafe.Pointer(p)), n))
	if size != 0 {
		return C.int32_t(size)
	}
	return status(err)
}

//export bt_write
func bt_write(h C.bt_handle_t, p *C.uint8_t, n C.int32_t) C.int32_t {
	return transfer(h, p, n, bt.Modem.Write)
}

//export bt_read
func bt_read(h C.bt_handle_t, p *C.uint8_t, n C.int32_t) C.int32_t {
	return transfer(h, p, n, bt.Modem.ReadAvailable)
}

//export bt_write_bits
func bt_write_bits(h C.bt_handle_t, p *C.uint8_t, n C.int32_t) C.int32_t {
	return transfer(h, p, n, bt.Modem.WriteBits)
}

//export bt_read_bits
func bt_read_bits(h C.bt_handle_t, p *C.uint8_t, n C.int32_t) C.int32_t {
	return transfer(h, p, n, bt.Modem.ReadBits)
}

//export bt_send_break
func bt_send_break(h C.bt_handle_t, d C.uint32_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	return status(m.SendBreak(ms(d)))
}

//export bt_stats
func bt_stats(h C.bt_handle_t, out *C.bt_stats_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	if out == nil {
		return C.BT_INVALID
	}
	s := m.Stats()
	*out = C.bt_stats_t{rx_bytes: C.uint64_t(s.RxBytes), tx_bytes: C.uint64_t(s.TxBytes), rx_bits: C.uint64_t(s.RxBits), tx_bits: C.uint64_t(s.TxBits),
		rx_samples: C.uint64_t(s.RxSamples), tx_samples: C.uint64_t(s.TxSamples), framing_errors: C.uint64_t(s.FramingErrors), parity_errors: C.uint64_t(s.ParityErrors),
		breaks: C.uint64_t(s.Breaks), overflows: C.uint64_t(s.Overflows), dropped_events: C.uint64_t(s.DroppedEvents),
		carrier_frequency: C.double(s.CarrierFrequency), signal_level_dbm0: C.double(s.SignalLevelDBm0), timing_error: C.double(s.TimingError)}
	return 0
}

//export bt_next_event
func bt_next_event(h C.bt_handle_t, out *C.bt_event_t) C.int32_t {
	m := lookup(h)
	if m == nil {
		return C.BT_BAD_HANDLE
	}
	if out == nil {
		return C.BT_INVALID
	}
	var e [1]bt.Event
	if m.ReadEvents(e[:]) == 0 {
		return 0
	}
	*out = C.bt_event_t{sample_index: C.uint64_t(e[0].SampleIndex), value: C.double(e[0].Value), _type: C.int32_t(e[0].Type), error: status(e[0].Err)}
	return 1
}

type tones struct {
	sync.Mutex
	tx *dtmf.Generator
	rx *dtmf.Detector
}

func (*tones) Close() error { return nil }

//export bt_dtmf_create
func bt_dtmf_create(rate, tone, gap C.uint32_t, level C.double, out *C.bt_handle_t) C.int32_t {
	if out == nil {
		return C.BT_INVALID
	}
	tx, err := dtmf.NewGenerator(dtmf.Config{SampleRate: int(rate), Tone: ms(tone), Gap: ms(gap), LevelDBm0: float64(level)})
	if err != nil {
		return C.BT_INVALID
	}
	rx, err := dtmf.NewDetector(int(rate))
	if err != nil {
		return C.BT_INVALID
	}
	*out = store(&tones{tx: tx, rx: rx})
	return 0
}

//export bt_dtmf_queue
func bt_dtmf_queue(h C.bt_handle_t, p *C.char, n C.int32_t) C.int32_t {
	d := get[*tones](h)
	if d == nil {
		return C.BT_BAD_HANDLE
	}
	if n < 0 || n > 0 && p == nil {
		return C.BT_INVALID
	}
	d.Lock()
	defer d.Unlock()
	err := d.tx.Queue(unsafe.String((*byte)(unsafe.Pointer(p)), n))
	if err == dtmf.ErrFull {
		return C.BT_FULL
	}
	if err != nil {
		return C.BT_INVALID
	}
	return 0
}

//export bt_dtmf_generate
func bt_dtmf_generate(h C.bt_handle_t, p *C.int16_t, n C.int32_t) C.int32_t {
	d := get[*tones](h)
	if d == nil {
		return C.BT_BAD_HANDLE
	}
	if n < 0 || n > 0 && p == nil {
		return C.BT_INVALID
	}
	d.Lock()
	defer d.Unlock()
	return C.int32_t(d.tx.Generate(unsafe.Slice((*int16)(unsafe.Pointer(p)), n)))
}

//export bt_dtmf_detect
func bt_dtmf_detect(h C.bt_handle_t, p *C.int16_t, n C.int32_t, dst *C.char, capacity C.int32_t) C.int32_t {
	d := get[*tones](h)
	if d == nil {
		return C.BT_BAD_HANDLE
	}
	if n < 0 || n > 0 && p == nil || dst == nil || capacity < 1+n/160 {
		return C.BT_INVALID
	}
	d.Lock()
	defer d.Unlock()
	buf := unsafe.Slice((*byte)(unsafe.Pointer(dst)), capacity)
	return C.int32_t(len(d.rx.Detect(buf[:0], unsafe.Slice((*int16)(unsafe.Pointer(p)), n))))
}
