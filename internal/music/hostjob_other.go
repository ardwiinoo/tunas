//go:build !windows

package music

type job struct{}

func newJob() (*job, error)                       { return nil, nil }
func (*job) assign(uint32) error                  { return nil }
func (*job) pids() []uint32                       { return nil }
func (*job) close()                               {}
func processMemory(uint32) (uint64, uint64, bool) { return 0, 0, false }
