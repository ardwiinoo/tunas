package agent

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// The per-sample cost of the overtime question (it runs every 10 s).
func BenchmarkStepOvertime(b *testing.B) {
	buf, err := OpenBuffer(filepath.Join(b.TempDir(), "b.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer buf.Close()
	a := &Agent{Cfg: testCfg(), Buf: buf}
	a.init()
	a.setOvertimeState(&OvertimeState{WorkEnd: "17:00", Workday: true, Remind: true, Grace: 15})
	ctx := context.Background()
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC) // before work end: the common path
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		now = now.Add(10 * time.Second)
		a.stepOvertime(ctx, now, false, "work")
	}
}
