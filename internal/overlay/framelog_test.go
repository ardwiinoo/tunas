package overlay

import (
	"strconv"
	"testing"
	"time"
)

func TestFrameLogPercentileAndSlowFrames(t *testing.T) {
	var f FrameLog
	var slow []string
	f.OnSlow = func(part string, ms int) { slow = append(slow, part+":"+itoaMs(ms)) }
	if f.StatusText() != "" {
		t.Fatal("a card that was never opened must not show a line")
	}
	for i := 1; i <= 100; i++ { // 1..100 ms
		f.Add("draw", time.Duration(i)*time.Millisecond)
	}
	p, n := f.P95()
	if n != 100 || p != 95*time.Millisecond {
		t.Fatalf("p95 %v of %d", p, n)
	}
	if len(slow) != 68 { // 33..100 ms are over 32 ms
		t.Fatalf("slow frames logged: %d", len(slow))
	}
	if slow[0] != "draw:33" {
		t.Fatalf("first slow frame %q", slow[0])
	}
	if got := f.StatusText(); got != "kartu: p95 95 ms (100 bingkai)" {
		t.Fatalf("%q", got)
	}
	f.Reset()
	if _, n := f.P95(); n != 0 {
		t.Fatal("reset")
	}
}

func itoaMs(ms int) string { return strconv.Itoa(ms) }

func TestFrameLogDoesNotAllocate(t *testing.T) {
	var f FrameLog
	f.OnSlow = func(string, int) {}
	if a := testing.AllocsPerRun(200, func() { f.Add("draw", 5*time.Millisecond); f.Add("draw", 40*time.Millisecond) }); a != 0 {
		t.Fatalf("%v allocations per frame", a)
	}
}

func TestFrameLogKeepsOnlyTheLast128(t *testing.T) {
	var f FrameLog
	for i := 0; i < 500; i++ {
		f.Add("draw", time.Second) // old slow frames
	}
	for i := 0; i < 128; i++ {
		f.Add("draw", time.Millisecond)
	}
	if p, n := f.P95(); n != 128 || p != time.Millisecond {
		t.Fatalf("%v %d", p, n)
	}
}
