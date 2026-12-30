// Command capi is the core as a C library for the Qt app. Every value that crosses is JSON.
package main

/*
#include <stdlib.h>
#include <string.h>
typedef void (*ky_callback)(void *ctx, long long id, const char *json);
static inline void ky_invoke(ky_callback cb, void *ctx, long long id, const char *json) { cb(ctx, id, json); }
*/
import "C"

import (
	"encoding/json"
	"sync"
	"unsafe"

	"github.com/Busnes-app/kymessages-desktop/core/session"
)

var (
	mu      sync.RWMutex // held for reading while a callback runs, so ky_stop can wait for it
	app     *session.App
	cb      C.ky_callback
	context unsafe.Pointer
)

func send(id int64, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		raw = []byte(`{"error":{"message":"Something went wrong.","code":""}}`)
	}
	text := C.CString(string(raw))
	defer func() { // it may hold a recovery key or a message
		C.memset(unsafe.Pointer(text), 0, C.size_t(len(raw)))
		C.free(unsafe.Pointer(text))
		clear(raw)
	}()
	mu.RLock()
	defer mu.RUnlock()
	if cb != nil {
		C.ky_invoke(cb, context, C.longlong(id), text)
	}
}

// ky_start starts the core. The callback runs on any thread and must copy the text before it
// returns: with an answer's own id and {"ok":…} or {"error":{"message","code"}}, or with id 0
// and {"event":…,"data":…}.
//
//export ky_start
func ky_start(config *C.char, callback C.ky_callback, ctx unsafe.Pointer) C.int {
	var cfg session.Config
	if json.Unmarshal([]byte(C.GoString(config)), &cfg) != nil || cfg.AppID == "" || cfg.DataDir == "" {
		return -1
	}
	mu.Lock()
	defer mu.Unlock()
	if app != nil {
		return -1
	}
	cb, context = callback, ctx
	app = session.New(cfg, func(event string, data any) {
		send(0, map[string]any{"event": event, "data": data})
	})
	return 0
}

// ky_call makes a call and returns at once. 0: its answer comes to the callback under id, unless
// ky_stop comes first. -1: the core is not running, so no answer will come.
//
//export ky_call
func ky_call(id C.longlong, method, args *C.char) C.int {
	name, raw := C.GoString(method), []byte(C.GoString(args))
	mu.RLock()
	a := app
	mu.RUnlock()
	if a == nil {
		return -1
	}
	go func() {
		out, err := a.Call(name, raw)
		if err != nil {
			send(int64(id), map[string]any{"error": session.Describe(err)})
			return
		}
		send(int64(id), map[string]any{"ok": out})
	}()
	return 0
}

// ky_stop stops the core. No callback runs after it returns.
//
//export ky_stop
func ky_stop() {
	mu.Lock()
	a := app
	app, cb, context = nil, nil, nil
	mu.Unlock()
	if a != nil {
		a.Quit()
	}
}

func main() {}
