package agent

import (
	"log/slog"
	"testing"
)

func TestCharPosStaysOnTheLaptop(t *testing.T) {
	a := &Agent{Cfg: testCfg(), Buf: openBuf(t), Log: slog.New(slog.DiscardHandler)}
	a.init()
	if got := a.CharPos(); got != "" {
		t.Fatalf("a position before any was saved: %q", got)
	}
	a.SetCharPos(`{"m":"\\.\DISPLAY1","x":0.5,"y":0.25}`)
	if got := a.CharPos(); got != `{"m":"\\.\DISPLAY1","x":0.5,"y":0.25}` {
		t.Fatalf("saved position = %q", got)
	}
	a.SetCharPos("") // the default corner again
	if got := a.CharPos(); got != "" {
		t.Fatalf("cleared position = %q", got)
	}
	var none Agent // no buffer: nothing happens, nothing panics
	none.Log = slog.New(slog.DiscardHandler)
	none.SetCharPos("x")
	if none.CharPos() != "" {
		t.Fatal("a position without a buffer")
	}
	if kvCharPos != "char.pos" {
		t.Fatal("the key changed")
	}
}
