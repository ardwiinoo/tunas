package config

import (
	"strings"
	"testing"
)

func TestPrivacyDefaults(t *testing.T) {
	c, err := ParseAgent(nil)
	if err != nil {
		t.Fatal(err)
	}
	p := c.Privacy
	if !p.Enabled || p.Style != "frost" || p.Strength != 0.97 || p.Zone != "list" || p.Reveal != "hover" ||
		p.RevealDelayMs != 250 || p.ReblurAfterS != 8 || p.ReblurOnLeaveMs != 400 || p.Hotkey != "Ctrl+Alt+B" || p.ListLeftPx != 68 || p.ListWidthPx != 380 || p.RowHeightPx != 76 || p.Look != "aurora" {
		t.Fatalf("defaults: %+v", p)
	}
	if len(p.Apps) != 1 || p.Apps[0].Name != "WhatsApp" || len(p.Apps[0].Exe) != 2 {
		t.Fatalf("default app: %+v", p.Apps)
	}
}

func TestPrivacyFromYAML(t *testing.T) {
	c, err := ParseAgent([]byte(`
privacy:
  zone: chat
  look: noir
  list_left_px: 80
  reveal: hotkey
  strength: 0.9
  hotkey: ""
  apps:
    - {name: Telegram, exe: [Telegram.exe]}
`))
	if err != nil {
		t.Fatal(err)
	}
	p := c.Privacy
	if p.Zone != "chat" || p.Look != "noir" || p.ListLeftPx != 80 || p.ListWidthPx != 380 || p.Reveal != "hotkey" || p.Hotkey != "" || p.Strength != 0.9 || p.ReblurAfterS != 8 {
		t.Fatalf("%+v", p)
	}
	if len(p.Apps) != 1 || p.Apps[0].Name != "Telegram" {
		t.Fatalf("a list in the file replaces the default list: %+v", p.Apps)
	}
}

func TestPrivacyRejects(t *testing.T) {
	cases := map[string]string{
		"style":     "privacy: {style: blur}",
		"strength1": "privacy: {strength: 0.5}",
		"strength2": "privacy: {strength: 1}",
		"zone":      "privacy: {zone: top}",
		"look":      "privacy: {look: neon}",
		"left":      "privacy: {list_left_px: -1}",
		"left2":     "privacy: {list_left_px: 601}",
		"width":     "privacy: {list_width_px: 50}",
		"row":       "privacy: {row_height_px: 5}",
		"reveal":    "privacy: {reveal: always}",
		"delay":     "privacy: {reveal_delay_ms: -1}",
		"reblur":    "privacy: {reblur_after_s: 0}",
		"leave":     "privacy: {reblur_on_leave_ms: 99999}",
		"hotkey":    "privacy: {hotkey: B}",
		"hotkey2":   "privacy: {hotkey: Ctrl+Alt}",
		"noname":    "privacy: {apps: [{exe: [X.exe]}]}",
		"noexe":     "privacy: {apps: [{name: X}]}",
		"emptyexe":  "privacy: {apps: [{name: X, exe: [\"\"]}]}",
		"path":      `privacy: {apps: [{name: X, exe: ['C:\x\X.exe']}]}`,
	}
	for name, y := range cases {
		if _, err := ParseAgent([]byte(y)); err == nil {
			t.Errorf("%s: expected an error", name)
		} else if !strings.Contains(err.Error(), "privacy") && !strings.Contains(err.Error(), "hotkey") {
			t.Errorf("%s: the message does not say what is wrong: %v", name, err)
		}
	}
}

func TestParseHotkey(t *testing.T) {
	ok := map[string][2]uint32{
		"Ctrl+Alt+B":         {HotCtrl | HotAlt, 'B'},
		"ctrl+shift+9":       {HotCtrl | HotShift, '9'},
		"Win+F12":            {HotWin, 0x7B},
		"Alt+F1":             {HotAlt, 0x70},
		" Ctrl + Alt + b ":   {HotCtrl | HotAlt, 'B'},
		"Control+Shift+Z":    {HotCtrl | HotShift, 'Z'},
		"Ctrl+Alt+Shift+F24": {HotCtrl | HotAlt | HotShift, 0x87},
	}
	for s, want := range ok {
		m, vk, err := ParseHotkey(s)
		if err != nil || m != want[0] || vk != want[1] {
			t.Errorf("%q: %x %x %v, want %x %x", s, m, vk, err, want[0], want[1])
		}
	}
	for _, s := range []string{"", "B", "Ctrl", "Ctrl+", "Ctrl+Ctrl+B", "Ctrl+F0", "Ctrl+F25", "Ctrl+F01", "Ctrl+Enter", "Foo+B", "Ctrl+Alt+BB", "Ctrl+Alt+-"} {
		if _, _, err := ParseHotkey(s); err == nil {
			t.Errorf("%q should be rejected", s)
		}
	}
}

func TestSpotifyConfig(t *testing.T) {
	c, err := ParseAgent([]byte("server_url: https://tunas.example.com\nspotify:\n  client_id: d458817ec3554601a9740a6324b48f71\n"))
	if err != nil || c.Spotify.ClientID == "" || c.Spotify.IdleCloseMin != 15 {
		t.Fatalf("%v %+v", err, c.Spotify)
	}
	for _, bad := range []string{"client_id: nothex", "client_id: D458817EC3554601A9740A6324B48F71", "idle_close_min: 0", "idle_close_min: 999"} {
		if _, err := ParseAgent([]byte("server_url: https://tunas.example.com\nspotify:\n  " + bad + "\n")); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	if _, err := ParseAgent([]byte("server_url: https://tunas.example.com\n")); err != nil {
		t.Fatal("no spotify block must be fine:", err)
	}
}

func TestMusicConfig(t *testing.T) {
	base := "server_url: https://tunas.example.com\n"
	c, err := ParseAgent([]byte(base))
	if err != nil || c.Music.Announce != "auto" || c.Music.NPSeconds != 6 || !c.Music.Artwork {
		t.Fatalf("defaults: %v %+v", err, c.Music)
	}
	c, err = ParseAgent([]byte(base + "music:\n  announce: off\n  np_seconds: 15\n  artwork: false\n"))
	if err != nil || c.Music.Announce != "off" || c.Music.NPSeconds != 15 || c.Music.Artwork {
		t.Fatalf("set: %v %+v", err, c.Music)
	}
	for _, bad := range []string{"announce: sometimes", "announce: ''", "np_seconds: 2", "np_seconds: 16", "np_seconds: 0", "artwork: maybe"} {
		if _, err := ParseAgent([]byte(base + "music:\n  " + bad + "\n")); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
