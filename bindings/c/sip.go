//go:build cgo

package main

/*
#define BT_IMPLEMENTATION
#include "baudtone.h"
*/
import "C"

import (
	"context"
	"errors"
	"io"
	"strings"
	"time"
	"unsafe"

	"baudtone/sip"
	"baudtone/stream"
)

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
	return bt_phone_create_media(ip, port, user, password, codecs, 0, 0, out)
}

//export bt_phone_create_media
func bt_phone_create_media(ip *C.char, port C.uint16_t, user, password, codecs *C.char, jitter, autoG711 C.uint32_t, out *C.bt_handle_t) C.int32_t {
	if out == nil || autoG711 > 1 {
		return C.BT_INVALID
	}
	cfg := sip.Config{JitterBuffer: ms(jitter), AutoG711: autoG711 == 1}
	if codecs != nil {
		cfg.Codecs = strings.Split(C.GoString(codecs), ",")
	}
	return createPhone(ip, port, user, password, cfg, out)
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

//export bt_register
func bt_register(h C.bt_handle_t, uri *C.char, expiry, keepalive, timeout C.uint32_t, out *C.bt_handle_t) C.int32_t {
	p := get[*sip.Phone](h)
	if p == nil {
		return C.BT_BAD_HANDLE
	}
	if uri == nil || out == nil {
		return C.BT_INVALID
	}
	ctx, cancel := callContext(timeout)
	defer cancel()
	r, err := p.Register(ctx, C.GoString(uri), sip.RegisterOptions{Expiry: time.Duration(expiry) * time.Second, KeepAlive: time.Duration(keepalive) * time.Second})
	if err != nil {
		return status(err)
	}
	*out = store(r)
	return C.BT_OK
}

//export bt_registration_done
func bt_registration_done(h C.bt_handle_t) C.int32_t {
	r := get[*sip.Registration](h)
	if r == nil {
		return C.BT_BAD_HANDLE
	}
	select {
	case <-r.Done():
		return 1
	default:
		return 0
	}
}

//export bt_call_rtp_stats
func bt_call_rtp_stats(h C.bt_handle_t, out *C.bt_rtp_stats_t) C.int32_t {
	c := get[*stream.Conn](h)
	if c == nil {
		return C.BT_BAD_HANDLE
	}
	if out == nil {
		return C.BT_INVALID
	}
	s := c.RTPStats()
	*out = C.bt_rtp_stats_t{
		received: C.uint64_t(s.Received), sent: C.uint64_t(s.Sent), reordered: C.uint64_t(s.Reordered),
		late: C.uint64_t(s.Late), duplicates: C.uint64_t(s.Duplicates), dropped: C.uint64_t(s.Dropped),
		missing_samples: C.uint64_t(s.MissingSamples), jitter_ns: C.uint64_t(s.Jitter),
		codec_changes: C.uint64_t(s.CodecChanges), switch_failures: C.uint64_t(s.SwitchFailures),
		clock_drift_ppm: C.double(s.ClockDriftPPM),
	}
	return C.BT_OK
}

//export bt_call_renegotiate
func bt_call_renegotiate(h C.bt_handle_t, codec *C.char, timeout C.uint32_t) C.int32_t {
	c := get[*stream.Conn](h)
	if c == nil {
		return C.BT_BAD_HANDLE
	}
	if codec == nil {
		return C.BT_INVALID
	}
	ctx, cancel := callContext(timeout)
	defer cancel()
	return status(c.Renegotiate(ctx, C.GoString(codec)))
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

func call(h C.bt_handle_t, uri *C.char, c *C.bt_config_t, link C.uint32_t, options *C.bt_line_options_t, timeout C.uint32_t, out *C.bt_handle_t) C.int32_t {
	p := get[*sip.Phone](h)
	if p == nil {
		return C.BT_BAD_HANDLE
	}
	cfg, err := lineConfig(c, link, options)
	if out == nil || err != nil {
		return C.BT_INVALID
	}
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
	return bt_accept_ex(h, c, 0, nil, timeout, out)
}

//export bt_accept_link
func bt_accept_link(h C.bt_handle_t, c *C.bt_config_t, link, timeout C.uint32_t, out *C.bt_handle_t) C.int32_t {
	return bt_accept_ex(h, c, link, nil, timeout, out)
}

//export bt_accept_ex
func bt_accept_ex(h C.bt_handle_t, c *C.bt_config_t, link C.uint32_t, options *C.bt_line_options_t, timeout C.uint32_t, out *C.bt_handle_t) C.int32_t {
	return call(h, nil, c, link, options, timeout, out)
}

//export bt_dial
func bt_dial(h C.bt_handle_t, uri *C.char, c *C.bt_config_t, timeout C.uint32_t, out *C.bt_handle_t) C.int32_t {
	return bt_dial_ex(h, uri, c, 0, nil, timeout, out)
}

//export bt_dial_link
func bt_dial_link(h C.bt_handle_t, uri *C.char, c *C.bt_config_t, link, timeout C.uint32_t, out *C.bt_handle_t) C.int32_t {
	return bt_dial_ex(h, uri, c, link, nil, timeout, out)
}

//export bt_dial_ex
func bt_dial_ex(h C.bt_handle_t, uri *C.char, c *C.bt_config_t, link C.uint32_t, options *C.bt_line_options_t, timeout C.uint32_t, out *C.bt_handle_t) C.int32_t {
	if uri == nil {
		return C.BT_INVALID
	}
	return call(h, uri, c, link, options, timeout, out)
}

func callContext(timeout C.uint32_t) (context.Context, context.CancelFunc) {
	if timeout == 0 {
		return context.WithCancel(context.Background())
	}
	return context.WithTimeout(context.Background(), ms(timeout))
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
