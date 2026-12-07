package config

import (
	"errors"
	"fmt"
	"strings"
)

// AgentPrivacy is the privacy curtain (PRD Fase 21): a window of the agent laid over
// the windows of chat apps (WhatsApp Desktop by default) so that a shared screen does
// not show the chat. It reads only the position, the size and the process name of a
// window, never its title or its content.
type AgentPrivacy struct {
	Enabled         bool         `yaml:"enabled"`
	Style           string       `yaml:"style"`    // frost (default); acrylic is the experiment of 21b
	Look            string       `yaml:"look"`     // aurora (default) | mono | noir: the colours of frost
	Strength        float64      `yaml:"strength"` // opacity of the curtain, 0.80 .. 0.99
	Apps            []PrivacyApp `yaml:"apps"`
	Zone            string       `yaml:"zone"`          // list (default) | all | chat
	ListLeftPx      int          `yaml:"list_left_px"`  // where the chat list starts in the window, logical px (past the icon rail)
	ListWidthPx     int          `yaml:"list_width_px"` // how wide the chat list is, logical px
	RowHeightPx     int          `yaml:"row_height_px"` // the height of the strip that opens under the cursor in the list
	Reveal          string       `yaml:"reveal"`        // hover | click | hotkey
	RevealDelayMs   int          `yaml:"reveal_delay_ms"`
	ReblurAfterS    int          `yaml:"reblur_after_s"`
	ReblurOnLeaveMs int          `yaml:"reblur_on_leave_ms"`
	Hotkey          string       `yaml:"hotkey"` // "" = none
}

// PrivacyApp is one app to cover: a process file name (any of Exe) and, when given, the
// window class. Name is for the menu only.
type PrivacyApp struct {
	Name  string   `yaml:"name"`
	Exe   []string `yaml:"exe"`
	Class string   `yaml:"class"`
}

// DefaultStrength is how opaque the curtain is. It was 0.94 in 21a; at that value 6 % of the
// chat still showed through, enough to read a contact name on a screenshot (see
// docs/DECISIONS.md), so it is 0.97 now.
const DefaultStrength = 0.97

// The looks of frost and the range of the list geometry (also used for what the owner sets
// with "Atur daftar chat…").
const (
	LookAurora = "aurora"
	LookMono   = "mono"
	LookNoir   = "noir"

	ListLeftMin, ListLeftMax   = 0, 600
	ListWidthMin, ListWidthMax = 120, 1200
)

// DefaultPrivacy is the default: WhatsApp Desktop. WhatsApp is installed as a Store
// package; its process is WhatsApp.Root.exe and its main window has the class of a WinUI
// window (read on a real installation, see docs/DECISIONS.md).
func DefaultPrivacy() AgentPrivacy {
	return AgentPrivacy{
		Enabled: true, Style: "frost", Look: "aurora", Strength: DefaultStrength,
		Apps: []PrivacyApp{{Name: "WhatsApp", Exe: []string{"WhatsApp.exe", "WhatsApp.Root.exe"}, Class: "WinUIDesktopWin32WindowClass"}},
		Zone: "list", ListLeftPx: 68, ListWidthPx: 380, RowHeightPx: 76, Reveal: "hover",
		RevealDelayMs: 250, ReblurAfterS: 8, ReblurOnLeaveMs: 400, Hotkey: "Ctrl+Alt+B",
	}
}

// Hotkey modifiers (the values of RegisterHotKey).
const (
	HotAlt   = 0x1
	HotCtrl  = 0x2
	HotShift = 0x4
	HotWin   = 0x8
)

// ParseHotkey reads "Ctrl+Alt+B": at least one modifier and one key (A-Z, 0-9, F1-F24).
func ParseHotkey(s string) (mods, vk uint32, err error) {
	parts := strings.Split(strings.TrimSpace(s), "+")
	if len(parts) < 2 {
		return 0, 0, fmt.Errorf("hotkey %q: need a modifier and a key, like Ctrl+Alt+B", s)
	}
	for _, p := range parts[:len(parts)-1] {
		var m uint32
		switch strings.ToLower(strings.TrimSpace(p)) {
		case "ctrl", "control":
			m = HotCtrl
		case "alt":
			m = HotAlt
		case "shift":
			m = HotShift
		case "win", "windows":
			m = HotWin
		default:
			return 0, 0, fmt.Errorf("hotkey %q: unknown modifier %q", s, p)
		}
		if mods&m != 0 {
			return 0, 0, fmt.Errorf("hotkey %q: modifier %q twice", s, p)
		}
		mods |= m
	}
	key := strings.ToUpper(strings.TrimSpace(parts[len(parts)-1]))
	switch {
	case len(key) == 1 && key[0] >= 'A' && key[0] <= 'Z', len(key) == 1 && key[0] >= '0' && key[0] <= '9':
		vk = uint32(key[0]) // the virtual key code of a letter or digit is its ASCII code
	case len(key) >= 2 && key[0] == 'F':
		var n int
		if _, e := fmt.Sscanf(key[1:], "%d", &n); e != nil || n < 1 || n > 24 || fmt.Sprint(n) != key[1:] {
			return 0, 0, fmt.Errorf("hotkey %q: unknown key %q", s, key)
		}
		vk = 0x70 + uint32(n-1) // VK_F1 = 0x70
	default:
		return 0, 0, fmt.Errorf("hotkey %q: unknown key %q (use A-Z, 0-9 or F1-F24)", s, key)
	}
	return mods, vk, nil
}

func (p AgentPrivacy) validate() []error {
	var errs []error
	bad := func(format string, a ...any) { errs = append(errs, fmt.Errorf("privacy: "+format, a...)) }
	switch p.Style {
	case "frost", "acrylic":
	default:
		bad("style %q invalid (use frost or acrylic)", p.Style)
	}
	if p.Strength < 0.80 || p.Strength > 0.99 {
		bad("strength must be 0.80..0.99")
	}
	switch p.Look {
	case LookAurora, LookMono, LookNoir:
	default:
		bad("look %q invalid (use aurora, mono or noir)", p.Look)
	}
	switch p.Zone {
	case "all", "list", "chat":
	default:
		bad("zone %q invalid (use list, all or chat)", p.Zone)
	}
	if p.ListLeftPx < ListLeftMin || p.ListLeftPx > ListLeftMax {
		bad("list_left_px must be 0..600")
	}
	if p.ListWidthPx < ListWidthMin || p.ListWidthPx > ListWidthMax {
		bad("list_width_px must be 120..1200")
	}
	if p.RowHeightPx < 30 || p.RowHeightPx > 300 {
		bad("row_height_px must be 30..300")
	}
	switch p.Reveal {
	case "hover", "click", "hotkey":
	default:
		bad("reveal %q invalid (use hover, click or hotkey)", p.Reveal)
	}
	if p.RevealDelayMs < 0 || p.RevealDelayMs > 5000 {
		bad("reveal_delay_ms must be 0..5000")
	}
	if p.ReblurAfterS < 1 || p.ReblurAfterS > 600 {
		bad("reblur_after_s must be 1..600")
	}
	if p.ReblurOnLeaveMs < 0 || p.ReblurOnLeaveMs > 10000 {
		bad("reblur_on_leave_ms must be 0..10000")
	}
	if p.Hotkey != "" {
		if _, _, err := ParseHotkey(p.Hotkey); err != nil {
			errs = append(errs, fmt.Errorf("privacy: %w", err))
		}
	}
	for i, a := range p.Apps {
		if err := a.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("privacy.apps[%d]: %w", i, err))
		}
	}
	return errs
}

// Validate rejects an empty entry: it would cover every window.
func (a PrivacyApp) Validate() error {
	if strings.TrimSpace(a.Name) == "" {
		return errors.New("name is empty")
	}
	if len(a.Exe) == 0 {
		return errors.New("exe is empty")
	}
	for _, e := range a.Exe {
		if strings.TrimSpace(e) == "" || strings.ContainsAny(e, `\/`) {
			return fmt.Errorf("exe %q must be a file name like WhatsApp.exe", e)
		}
	}
	return nil
}
