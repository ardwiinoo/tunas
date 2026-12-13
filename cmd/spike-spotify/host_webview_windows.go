//go:build windows

package main

import (
	"errors"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/jchv/go-webview2"
)

var (
	user32        = syscall.NewLazyDLL("user32.dll")
	pSetWindowPos = user32.NewProc("SetWindowPos")
	pShowWindow   = user32.NewProc("ShowWindow")
)

// webviewHost is variant (b): an embedded WebView2 in a window of our own, off the screen (or on it with -show).
type webviewHost struct {
	autoplayFlag bool
	show         bool
	dir          string
	wv           webview2.WebView
	ready        chan error
}

func (h *webviewHost) ProfileDir() string { return h.dir }

func (h *webviewHost) Start(pageURL string) error {
	var err error
	if h.dir, err = os.MkdirTemp("", "tunas-spike-wv2-"); err != nil {
		return err
	}
	if h.autoplayFlag {
		os.Setenv("WEBVIEW2_ADDITIONAL_BROWSER_ARGUMENTS", "--autoplay-policy=no-user-gesture-required")
	}
	h.ready = make(chan error, 1)
	go func() {
		runtime.LockOSThread() // the window and its message loop belong to this thread
		w := webview2.NewWithOptions(webview2.WebViewOptions{DataPath: h.dir, WindowOptions: webview2.WindowOptions{Title: "Tunas", Width: 320, Height: 240}})
		if w == nil {
			h.ready <- errors.New("WebView2 could not start (runtime missing?)")
			return
		}
		h.wv = w
		hwnd := uintptr(w.Window())
		if !h.show {
			// off the screen, not hidden: a hidden window may be throttled by the browser
			const swpNoSize, swpNoActivate, swpNoZ = 0x1, 0x10, 0x4
			x := -32000
			pSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(x), 0, 0, swpNoSize|swpNoActivate|swpNoZ) //nolint:errcheck
		}
		_ = unsafe.Pointer(nil)
		w.Navigate(pageURL)
		h.ready <- nil
		w.Run()
		w.Destroy()
	}()
	return <-h.ready
}

func (h *webviewHost) Stop() {
	if h.wv != nil {
		h.wv.Terminate()
	}
	killTree(h.dir)
	if h.dir != "" {
		_ = os.RemoveAll(h.dir)
	}
}
