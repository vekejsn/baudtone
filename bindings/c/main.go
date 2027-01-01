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
	"sync"

	bt "baudtone"
	"baudtone/fax"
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
