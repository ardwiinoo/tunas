package agent

import (
	"context"
	"time"
)

// kvBubbleSize is the buffer key of the bubble size the owner chose (Fase 15):
// {"w":..,"h":..} in logical px. It lives only here, on the laptop; the server
// never sees it.
const kvBubbleSize = "bubble.size"

// BubbleSize returns the saved size ("" when none or unreadable); the overlay
// parses and clamps it.
func (a *Agent) BubbleSize() string {
	if a.Buf == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	v, err := a.Buf.GetKV(ctx, kvBubbleSize)
	if err != nil {
		return ""
	}
	return v
}

// SetBubbleSize saves the size (once, when a drag ends; not on every move).
func (a *Agent) SetBubbleSize(s string) {
	if a.Buf == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := a.Buf.SetKV(ctx, kvBubbleSize, s); err != nil {
		a.Log.Debug("bubble size not saved", "err", err)
	}
}
