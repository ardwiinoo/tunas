package agent

import (
	"context"
	"time"
)

// The choices of the owner for the privacy curtain (Fase 21) live in the agent's buffer, on
// this laptop only: config.yaml is never written by the agent, and the server never sees them.
const (
	kvPrivacyPrefs  = "privacy.prefs"  // JSON: zone, reveal, switched-off apps, apps added from the tray
	kvPrivacyPaused = "privacy.paused" // "1" while the owner switched the curtains off until further notice
)

func (a *Agent) kvGet(key string) string {
	if a.Buf == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	v, err := a.Buf.GetKV(ctx, key)
	if err != nil {
		return ""
	}
	return v
}

func (a *Agent) kvSet(key, val string) {
	if a.Buf == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := a.Buf.SetKV(ctx, key, val); err != nil {
		a.Log.Debug("setting not saved", "key", key, "err", err)
	}
}

// PrivacyPrefs returns the saved choices ("" when none); the overlay parses them.
func (a *Agent) PrivacyPrefs() string { return a.kvGet(kvPrivacyPrefs) }

// SetPrivacyPrefs saves the choices.
func (a *Agent) SetPrivacyPrefs(s string) { a.kvSet(kvPrivacyPrefs, s) }

// PrivacyPaused says whether the curtains were switched off until further notice. The
// pause survives a restart of the agent.
func (a *Agent) PrivacyPaused() bool { return a.kvGet(kvPrivacyPaused) == "1" }

// SetPrivacyPaused saves the pause.
func (a *Agent) SetPrivacyPaused(paused bool) {
	v := ""
	if paused {
		v = "1"
	}
	a.kvSet(kvPrivacyPaused, v)
}
