//go:build windows

package agent

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// SHQueryUserNotificationState (shellapi.h, Shell32.dll; Windows Vista and
// later). It returns an HRESULT and writes a QUERY_USER_NOTIFICATION_STATE.
var procSHQueryUserNotificationState = windows.NewLazySystemDLL("shell32.dll").NewProc("SHQueryUserNotificationState")

type winNotify struct{}

func (winNotify) NotifyState() (NotifState, error) {
	var st int32
	hr, _, _ := procSHQueryUserNotificationState.Call(uintptr(unsafe.Pointer(&st)))
	if hr != 0 { // S_OK is 0
		return NotifUnknown, fmt.Errorf("SHQueryUserNotificationState: HRESULT 0x%08x", uint32(hr))
	}
	return NotifState(st), nil
}

// SystemNotifyState reads the state from Windows.
func SystemNotifyState() NotifyStateSource { return winNotify{} }
