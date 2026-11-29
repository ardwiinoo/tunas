//go:build !windows

package agent

// SystemPower has no source outside Windows: no battery warnings there.
func SystemPower() PowerSource { return nil }
