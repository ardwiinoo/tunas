//go:build windows

package agent

import (
	"errors"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// processMemoryCountersEx is PROCESS_MEMORY_COUNTERS_EX.
type processMemoryCountersEx struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
	PrivateUsage               uintptr
}

// processMemoryCountersEx2 is PROCESS_MEMORY_COUNTERS_EX2 (psapi.h).
type processMemoryCountersEx2 struct {
	processMemoryCountersEx
	PrivateWorkingSetSize uintptr
	SharedCommitUsage     uint64
}

var procGetProcessMemoryInfo = kernel32.NewProc("K32GetProcessMemoryInfo")

type winProc struct{}

// NewProcReader reads this process through GetProcessMemoryInfo and GetProcessTimes.
// The number the memory targets are about is the private working set
// (PROCESS_MEMORY_COUNTERS_EX2.PrivateWorkingSetSize, which is what Task
// Manager's Memory column shows). The commit charge (PrivateUsage) is a lot
// larger for a Go program that links SQLite and says little about RAM use; it
// is reported next to it. EX2 needs Windows 10 22H2 with the September 2023
// update or Windows 11 22H2 with it; on anything older the working set (an
// upper bound of the private part) is reported instead.
func NewProcReader() ProcReader { return winProc{} }

func (winProc) Read() (ProcSample, error) {
	h := windows.CurrentProcess()
	var mc2 processMemoryCountersEx2
	mc2.CB = uint32(unsafe.Sizeof(mc2))
	mc := mc2.processMemoryCountersEx
	private := uintptr(0)
	if r, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&mc2)), uintptr(mc2.CB)); r != 0 {
		mc, private = mc2.processMemoryCountersEx, mc2.PrivateWorkingSetSize
	} else { // an older Windows: the EX structure only
		mc = processMemoryCountersEx{}
		mc.CB = uint32(unsafe.Sizeof(mc))
		if r, _, err := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&mc)), uintptr(mc.CB)); r == 0 {
			return ProcSample{}, errors.New("GetProcessMemoryInfo: " + err.Error())
		}
		private = mc.WorkingSetSize
	}
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return ProcSample{}, err
	}
	ft := func(f windows.Filetime) time.Duration { // 100 ns units
		return time.Duration(uint64(f.HighDateTime)<<32|uint64(f.LowDateTime)) * 100
	}
	return ProcSample{PrivateBytes: uint64(private), CommitBytes: uint64(mc.PrivateUsage), WorkingSet: uint64(mc.WorkingSetSize), CPUTime: ft(kernel) + ft(user)}, nil
}
