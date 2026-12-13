//go:build windows

package music

import (
	"fmt"
	"math"
	"runtime"
	"syscall"
	"unsafe"
)

// The Windows audio session API (WASAPI) from Go without cgo: COM objects are called through their
// method tables. Only the default render device is looked at, and only sessions whose process is
// asked for are read or changed.

var (
	ole32           = syscall.NewLazyDLL("ole32.dll")
	pCoInitializeEx = ole32.NewProc("CoInitializeEx")
	pCoUninitialize = ole32.NewProc("CoUninitialize")
	pCoCreate       = ole32.NewProc("CoCreateInstance")
)

type guid struct {
	D1 uint32
	D2 uint16
	D3 uint16
	D4 [8]byte
}

var (
	clsidMMDeviceEnumerator  = guid{0xBCDE0395, 0xE52F, 0x467C, [8]byte{0x8E, 0x3D, 0xC4, 0x57, 0x92, 0x91, 0x69, 0x2E}}
	iidIMMDeviceEnumerator   = guid{0xA95664D2, 0x9614, 0x4F35, [8]byte{0xA7, 0x46, 0xDE, 0x8D, 0xB6, 0x36, 0x17, 0xE6}}
	iidIAudioSessionManager2 = guid{0x77AA99A0, 0x1BD6, 0x484F, [8]byte{0x8B, 0xC7, 0x2C, 0x65, 0x4C, 0x9A, 0x9B, 0x6F}}
	iidIAudioSessionControl2 = guid{0xBFB7FF88, 0x7239, 0x4FC9, [8]byte{0x8F, 0xA2, 0x07, 0xC9, 0x50, 0xBE, 0x9C, 0x6D}}
	iidIAudioMeter           = guid{0xC02216F6, 0x8C67, 0x4B5B, [8]byte{0x9D, 0x00, 0xD0, 0x08, 0xE7, 0x3E, 0x00, 0x64}}
	iidISimpleAudioVolume    = guid{0x87CE5498, 0x68D6, 0x44E5, [8]byte{0x92, 0x15, 0x6D, 0xA4, 0x7E, 0xF8, 0x83, 0xD8}}
)

// com is a COM interface pointer.
type com struct{ p unsafe.Pointer }

// call calls method number i of the table (IUnknown has 0 to 2).
func (c com) call(i int, args ...uintptr) uintptr {
	vt := *(*unsafe.Pointer)(c.p)
	fn := *(*uintptr)(unsafe.Add(vt, i*int(unsafe.Sizeof(uintptr(0)))))
	r, _, _ := syscall.SyscallN(fn, append([]uintptr{uintptr(c.p)}, args...)...)
	return r
}

func (c com) release() {
	if c.p != nil {
		c.call(2)
	}
}

func (c com) query(iid *guid) (com, error) {
	var out com
	if hr := c.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out.p))); hr != 0 {
		return com{}, fmt.Errorf("QueryInterface: 0x%x", hr)
	}
	return out, nil
}

type realAudio struct{}

// systemAudio is the real audio session reader.
func systemAudio() AudioSessions { return realAudio{} }

// each runs f for every session on the default device, on one locked OS thread with COM started.
func (realAudio) each(f func(pid uint32, ctl com) error) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// COINIT_MULTITHREADED = 0; S_FALSE (1) means it was already started on this thread: fine
	if hr, _, _ := pCoInitializeEx.Call(0, 0); hr != 0 && hr != 1 {
		return fmt.Errorf("CoInitializeEx: 0x%x", hr)
	}
	defer pCoUninitialize.Call()
	var enum com
	if hr, _, _ := pCoCreate.Call(uintptr(unsafe.Pointer(&clsidMMDeviceEnumerator)), 0, 0x17,
		uintptr(unsafe.Pointer(&iidIMMDeviceEnumerator)), uintptr(unsafe.Pointer(&enum.p))); hr != 0 {
		return fmt.Errorf("device enumerator: 0x%x", hr)
	}
	defer enum.release()
	// Every active output device, not only the default one: the browser may play on another device than the
	// "multimedia" default (headset, HDMI, a different role), and a reader that looks at one device would call
	// that "silent" while the sound is out.
	var devs com
	if hr := enum.call(3, 0, 1, uintptr(unsafe.Pointer(&devs.p))); hr != 0 { // EnumAudioEndpoints(eRender, DEVICE_STATE_ACTIVE)
		return fmt.Errorf("no output devices: 0x%x", hr)
	}
	defer devs.release()
	var nd uint32
	devs.call(3, uintptr(unsafe.Pointer(&nd)))
	for d := uint32(0); d < nd; d++ {
		var dev com
		if hr := devs.call(4, uintptr(d), uintptr(unsafe.Pointer(&dev.p))); hr != 0 {
			continue
		}
		err := eachSession(dev, f)
		dev.release()
		if err != nil {
			return err
		}
	}
	return nil
}

// eachSession runs f for every session of one output device.
func eachSession(dev com, f func(pid uint32, ctl com) error) error {
	var mgr com
	if hr := dev.call(3, uintptr(unsafe.Pointer(&iidIAudioSessionManager2)), 0x17, 0, uintptr(unsafe.Pointer(&mgr.p))); hr != 0 {
		return nil // a device without sessions
	}
	defer mgr.release()
	var list com
	if hr := mgr.call(5, uintptr(unsafe.Pointer(&list.p))); hr != 0 {
		return nil
	}
	defer list.release()
	var n int32
	list.call(3, uintptr(unsafe.Pointer(&n)))
	for i := int32(0); i < n; i++ {
		var ctl com
		if hr := list.call(4, uintptr(i), uintptr(unsafe.Pointer(&ctl.p))); hr != 0 {
			continue
		}
		c2, err := ctl.query(&iidIAudioSessionControl2)
		if err != nil {
			ctl.release()
			continue
		}
		var pid uint32
		c2.call(14, uintptr(unsafe.Pointer(&pid)))
		var err2 error
		if pid != 0 {
			err2 = f(pid, ctl)
		}
		c2.release()
		ctl.release()
		if err2 != nil {
			return err2
		}
	}
	return nil
}

func (a realAudio) Read(pids map[uint32]bool) ([]AudioSession, error) {
	var out []AudioSession
	err := a.each(func(pid uint32, ctl com) error {
		if !pids[pid] { // a session of another program is not even opened
			return nil
		}
		s := AudioSession{PID: pid, Volume: 1} // a volume that cannot be read is not "low"
		if m, err := ctl.query(&iidIAudioMeter); err == nil {
			m.call(3, uintptr(unsafe.Pointer(&s.Peak)))
			m.release()
		}
		if v, err := ctl.query(&iidISimpleAudioVolume); err == nil {
			var mute int32
			v.call(4, uintptr(unsafe.Pointer(&s.Volume)))
			v.call(6, uintptr(unsafe.Pointer(&mute)))
			s.Muted = mute != 0
			v.release()
		}
		out = append(out, s)
		return nil
	})
	return out, err
}

func (a realAudio) Repair(pids map[uint32]bool) (int, error) {
	changed := 0
	err := a.each(func(pid uint32, ctl com) error {
		if !pids[pid] {
			return nil
		}
		v, err := ctl.query(&iidISimpleAudioVolume)
		if err != nil {
			return nil
		}
		defer v.release()
		var vol float32
		var mute int32
		v.call(4, uintptr(unsafe.Pointer(&vol)))
		v.call(6, uintptr(unsafe.Pointer(&mute)))
		if mute == 0 && vol >= 1 {
			return nil
		}
		// the argument is a float by value: it goes in the low bits of the register on this ABI
		v.call(3, uintptr(math.Float32bits(1.0)), 0)
		v.call(5, 0, 0)
		changed++
		return nil
	})
	return changed, err
}
