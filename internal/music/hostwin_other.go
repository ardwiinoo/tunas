//go:build !windows

package music

// systemWindows: there is no window to quiet down outside Windows.
func systemWindows() WindowSystem { return nil }
