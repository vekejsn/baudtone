//go:build cgo

package main

/*
#define BT_IMPLEMENTATION
#include "baudtone.h"
*/
import "C"

import (
	"baudtone/fax"
	"baudtone/sip"
)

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
