//go:build windows

package agent

import "testing"

// The real reader on this process: the number the targets are about is the
// private working set, which is part of the working set and smaller than the
// commit charge of a Go program (page-file backed reservations).
func TestRealProcReaderReportsPrivateWorkingSet(t *testing.T) {
	s, err := NewProcReader().Read()
	if err != nil {
		t.Fatal(err)
	}
	if s.PrivateBytes == 0 || s.CommitBytes == 0 || s.WorkingSet == 0 {
		t.Fatalf("sample = %+v", s)
	}
	if s.PrivateBytes > s.WorkingSet {
		t.Errorf("private working set %d MB is larger than the working set %d MB", s.PrivateBytes>>20, s.WorkingSet>>20)
	}
	if s.PrivateBytes > s.CommitBytes {
		t.Errorf("private working set %d MB is larger than the commit charge %d MB", s.PrivateBytes>>20, s.CommitBytes>>20)
	}
	t.Logf("private working set %d MB, working set %d MB, commit %d MB", s.PrivateBytes>>20, s.WorkingSet>>20, s.CommitBytes>>20)
}
