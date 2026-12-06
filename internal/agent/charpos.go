package agent

import (
	"context"
	"time"
)

// kvCharPos is the buffer key of the place the owner put the character (Fase 19):
// {"m":"<monitor>","x":0.5,"y":0.5} (the middle of the character as a fraction of the
// work area). It lives only here, on the laptop; the server never sees it. An empty
// value means "the default corner".
const kvCharPos = "char.pos"

// CharPos returns the saved position ("" when none or unreadable); the overlay parses
// and checks it.
func (a *Agent) CharPos() string {
	if a.Buf == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	v, err := a.Buf.GetKV(ctx, kvCharPos)
	if err != nil {
		return ""
	}
	return v
}

// SetCharPos saves the position (once, when a move ends); "" clears it.
func (a *Agent) SetCharPos(s string) {
	if a.Buf == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := a.Buf.SetKV(ctx, kvCharPos, s); err != nil {
		a.Log.Debug("character position not saved", "err", err)
	}
}
