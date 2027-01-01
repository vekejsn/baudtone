//go:build cgo

package main

/*
#define BT_IMPLEMENTATION
#include "baudtone.h"
*/
import "C"

import (
	"sync"
	"unsafe"

	"baudtone/dtmf"
)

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
