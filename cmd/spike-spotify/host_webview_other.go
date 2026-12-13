//go:build !windows

package main

import "errors"

type webviewHost struct {
	autoplayFlag, show bool
}

func (h *webviewHost) ProfileDir() string { return "" }
func (h *webviewHost) Start(string) error { return errors.New("WebView2 exists only on Windows") }
func (h *webviewHost) Stop()              {}
