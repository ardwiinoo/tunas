package music

import "testing"

func TestSumJobMemoryCountsOnlyTheJobPids(t *testing.T) {
	const mb = 1 << 20
	mem := map[uint32][2]uint64{10: {100 * mb, 60 * mb}, 11: {50 * mb, 30 * mb}, 99: {700 * mb, 600 * mb}} // 99 is the owner's own Edge
	asked := map[uint32]bool{}
	probe := func(pid uint32) (uint64, uint64, bool) {
		asked[pid] = true
		m, ok := mem[pid]
		return m[0], m[1], ok
	}
	ws, priv, n := SumJobMemory([]uint32{10, 11, 12}, probe) // 12 already exited
	if ws != 150 || priv != 90 || n != 2 {
		t.Fatalf("got %d %d %d", ws, priv, n)
	}
	if asked[99] {
		t.Fatal("a process outside the job was read")
	}
	if _, _, n := SumJobMemory(nil, probe); n != 0 {
		t.Fatal("an empty job must count nothing")
	}
}
