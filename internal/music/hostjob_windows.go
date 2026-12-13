//go:build windows

package music

import (
	"sync"
	"syscall"
	"unsafe"
)

var (
	kernel32                  = syscall.NewLazyDLL("kernel32.dll")
	psapi                     = syscall.NewLazyDLL("psapi.dll")
	pCreateJobObjectW         = kernel32.NewProc("CreateJobObjectW")
	pSetInformationJobObject  = kernel32.NewProc("SetInformationJobObject")
	pAssignProcessToJobObject = kernel32.NewProc("AssignProcessToJobObject")
	pQueryInformationJob      = kernel32.NewProc("QueryInformationJobObject")
	pOpenProcess              = kernel32.NewProc("OpenProcess")
	pGetProcessMemoryInfo     = psapi.NewProc("GetProcessMemoryInfo")
)

// job is a Windows Job Object. With JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE, closing the handle (also when
// the agent itself ends) ends every process of the player.
type job struct {
	mu sync.Mutex // the guard asks for the pids while Stop closes the job
	h  syscall.Handle
}

type basicLimit struct {
	PerProcessUserTimeLimit, PerJobUserTimeLimit int64
	LimitFlags                                   uint32
	MinimumWorkingSetSize, MaximumWorkingSetSize uintptr
	ActiveProcessLimit                           uint32
	Affinity                                     uintptr
	PriorityClass, SchedulingClass               uint32
}

type extendedLimit struct {
	Basic                                                    basicLimit
	IoInfo                                                   [6]uint64
	ProcessMemoryLimit, JobMemoryLimit, PeakProcess, PeakJob uintptr
}

func newJob() (*job, error) {
	h, _, err := pCreateJobObjectW.Call(0, 0)
	if h == 0 {
		return nil, err
	}
	var info extendedLimit
	info.Basic.LimitFlags = 0x2000 // JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	r, _, err := pSetInformationJobObject.Call(h, 9, uintptr(unsafe.Pointer(&info)), unsafe.Sizeof(info))
	if r == 0 {
		syscall.CloseHandle(syscall.Handle(h))
		return nil, err
	}
	return &job{h: syscall.Handle(h)}, nil
}

// assign puts the process (and so the processes it starts from now on) in the Job.
func (j *job) assign(pid uint32) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	p, _, err := pOpenProcess.Call(0x0100|0x0001, 0, uintptr(pid)) // PROCESS_SET_QUOTA | PROCESS_TERMINATE
	if p == 0 {
		return err
	}
	defer syscall.CloseHandle(syscall.Handle(p))
	if r, _, err := pAssignProcessToJobObject.Call(uintptr(j.h), p); r == 0 {
		return err
	}
	return nil
}

// pids lists the processes in the Job.
func (j *job) pids() []uint32 {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.h == 0 {
		return nil
	}
	var buf [2 + 256]uintptr // JOBOBJECT_BASIC_PROCESS_ID_LIST: two counts, then the ids
	r, _, _ := pQueryInformationJob.Call(uintptr(j.h), 3, uintptr(unsafe.Pointer(&buf[0])), unsafe.Sizeof(buf), 0)
	if r == 0 {
		return nil
	}
	counts := (*[2]uint32)(unsafe.Pointer(&buf[0]))
	n := int(counts[1])
	var out []uint32
	for i := 0; i < n && i < 256; i++ {
		out = append(out, uint32(buf[1+i]))
	}
	return out
}

func (j *job) close() {
	if j == nil {
		return
	}
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.h != 0 {
		syscall.CloseHandle(j.h)
		j.h = 0
	}
}

type memCounters struct {
	Cb, PageFaultCount                                 uint32
	PeakWorkingSetSize, WorkingSetSize                 uintptr
	QuotaPeakPagedPoolUsage, QuotaPagedPoolUsage       uintptr
	QuotaPeakNonPagedPoolUsage, QuotaNonPagedPoolUsage uintptr
	PagefileUsage, PeakPagefileUsage, PrivateUsage     uintptr
}

// processMemory is the memProbe of the real system.
func processMemory(pid uint32) (ws, private uint64, ok bool) {
	p, _, _ := pOpenProcess.Call(0x1000|0x0010, 0, uintptr(pid)) // PROCESS_QUERY_LIMITED_INFORMATION | PROCESS_VM_READ
	if p == 0 {
		p, _, _ = pOpenProcess.Call(0x1000, 0, uintptr(pid))
		if p == 0 {
			return 0, 0, false
		}
	}
	defer syscall.CloseHandle(syscall.Handle(p))
	var m memCounters
	m.Cb = uint32(unsafe.Sizeof(m))
	if r, _, _ := pGetProcessMemoryInfo.Call(p, uintptr(unsafe.Pointer(&m)), uintptr(m.Cb)); r == 0 {
		return 0, 0, false
	}
	return uint64(m.WorkingSetSize), uint64(m.PrivateUsage), true
}
