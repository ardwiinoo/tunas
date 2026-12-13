//go:build windows

package music

import (
	"sync"
	"syscall"
	"unsafe"
)

var (
	user32           = syscall.NewLazyDLL("user32.dll")
	pEnumWindows     = user32.NewProc("EnumWindows")
	pGetClassNameW   = user32.NewProc("GetClassNameW")
	pGetWindowPID    = user32.NewProc("GetWindowThreadProcessId")
	pIsWindowVisible = user32.NewProc("IsWindowVisible")
	pGetWindowLongW  = user32.NewProc("GetWindowLongPtrW")
	pSetWindowLongW  = user32.NewProc("SetWindowLongPtrW")
	pGetWindow       = user32.NewProc("GetWindow")
	pSetWindowPos    = user32.NewProc("SetWindowPos")
)

type realWindows struct{}

// enumOut collects the windows of the EnumWindows call in progress. syscall.NewCallback slots are never
// released and Go allows about 2000 of them, so the callback is made once; the guard polls every few
// milliseconds, so a callback per call would crash the agent within minutes.
var (
	enumMu  sync.Mutex
	enumOut []WinInfo
	enumCB  = syscall.NewCallback(func(h uintptr, _ uintptr) uintptr {
		var cls [256]uint16
		var pid uint32
		pGetClassNameW.Call(h, uintptr(unsafe.Pointer(&cls[0])), 256)
		pGetWindowPID.Call(h, uintptr(unsafe.Pointer(&pid)))
		vis, _, _ := pIsWindowVisible.Call(h)
		ex, _, _ := pGetWindowLongW.Call(h, ^uintptr(19)) // GWL_EXSTYLE = -20
		own, _, _ := pGetWindow.Call(h, 4)                // GW_OWNER
		enumOut = append(enumOut, WinInfo{H: h, Class: syscall.UTF16ToString(cls[:]), PID: pid,
			Visible: vis != 0, Ex: uint32(ex), Owner: own})
		return 1
	})
)

func (realWindows) Windows() []WinInfo {
	enumMu.Lock()
	defer enumMu.Unlock()
	enumOut = nil
	pEnumWindows.Call(enumCB, 0)
	return enumOut
}

func (realWindows) SetExStyle(h uintptr, ex uint32) {
	pSetWindowLongW.Call(h, ^uintptr(19), uintptr(ex))
}

// Hide hides the window without activating it: SWP_NOSIZE|NOMOVE|NOZORDER|NOACTIVATE|HIDEWINDOW.
func (realWindows) Hide(h uintptr) { pSetWindowPos.Call(h, 0, 0, 0, 0, 0, 0x1|0x2|0x4|0x10|0x80) }

// systemWindows is the real window system.
func systemWindows() WindowSystem { return realWindows{} }

// Family walks the process list (a snapshot of the toolhelp API) for the children of root.
func (realWindows) Family(root uint32) map[uint32]bool {
	snap, err := syscall.CreateToolhelp32Snapshot(syscall.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer syscall.CloseHandle(snap)
	parent := map[uint32]uint32{}
	var e syscall.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = syscall.Process32First(snap, &e); err == nil; err = syscall.Process32Next(snap, &e) {
		parent[e.ProcessID] = e.ParentProcessID
	}
	fam := map[uint32]bool{}
	for pid := range parent {
		for p, n := pid, 0; n < 8; n++ { // a chain of parents, a few steps at most
			if p == root {
				fam[pid] = true
				break
			}
			p = parent[p]
		}
	}
	if _, ok := parent[root]; ok {
		fam[root] = true
	}
	return fam
}
