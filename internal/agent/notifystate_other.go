//go:build !windows

package agent

// SystemNotifyState has no source outside Windows: notifications are always accepted.
func SystemNotifyState() NotifyStateSource { return nil }
