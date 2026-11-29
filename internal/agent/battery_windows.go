//go:build windows

package agent

import (
	"errors"
	"unsafe"
)

// systemPowerStatus is SYSTEM_POWER_STATUS (winbase.h).
type systemPowerStatus struct {
	ACLineStatus        byte // 0 offline, 1 online, 255 unknown
	BatteryFlag         byte // 1 high, 2 low, 4 critical, 8 charging, 128 no system battery, 255 unknown
	BatteryLifePercent  byte // 0..100, 255 unknown
	SystemStatusFlag    byte // 1: battery saver on
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

var procGetSystemPowerStatus = kernel32.NewProc("GetSystemPowerStatus")

type winPower struct{}

// SystemPower reads GetSystemPowerStatus (Kernel32.dll; Windows XP and later).
// The call returns nonzero on success.
func SystemPower() PowerSource { return winPower{} }

func (winPower) PowerStatus() (PowerStatus, error) {
	var s systemPowerStatus
	if r, _, err := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&s))); r == 0 {
		return PowerStatus{}, errors.New("GetSystemPowerStatus: " + err.Error())
	}
	st := interpretPower(s.ACLineStatus, s.BatteryFlag, s.BatteryLifePercent)
	st.BatterySaver = s.SystemStatusFlag&1 != 0
	return st, nil
}
