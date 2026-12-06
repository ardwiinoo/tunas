package agent

import (
	"log/slog"
	"testing"
)

func TestBubbleSizeStaysOnTheLaptop(t *testing.T) {
	a := &Agent{Cfg: testCfg(), Buf: openBuf(t), Log: slog.New(slog.DiscardHandler)}
	a.init()
	if got := a.BubbleSize(); got != "" {
		t.Fatalf("a size before any was saved: %q", got)
	}
	a.SetBubbleSize(`{"w":420,"h":224}`)
	if got := a.BubbleSize(); got != `{"w":420,"h":224}` {
		t.Fatalf("saved size = %q", got)
	}
	a.SetBubbleSize(`{"w":300,"h":164}`)
	if got := a.BubbleSize(); got != `{"w":300,"h":164}` {
		t.Fatalf("reset size = %q", got)
	}
	var none Agent // no buffer: nothing happens, nothing panics
	none.Log = slog.New(slog.DiscardHandler)
	none.SetBubbleSize("x")
	if none.BubbleSize() != "" {
		t.Fatal("a size without a buffer")
	}
	if kvBubbleSize != "bubble.size" {
		t.Fatal("the key changed")
	}
}
