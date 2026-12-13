package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/ardwiinoo/tunas/internal/projects"
)

// Agent is the laptop agent configuration (%APPDATA%\tunas\config.yaml).
type Agent struct {
	ServerURL             string              `yaml:"server_url"`
	DeviceToken           string              `yaml:"device_token"`
	SampleIntervalSeconds int                 `yaml:"sample_interval_seconds"`
	FlushIntervalSeconds  int                 `yaml:"flush_interval_seconds"`
	IdleThresholdSeconds  int                 `yaml:"idle_threshold_seconds"`
	StoreTitles           bool                `yaml:"store_titles"`
	AppCategories         map[string][]string `yaml:"app_categories"`
	Forms                 AgentForms          `yaml:"forms"`
	Overlay               AgentOverlay        `yaml:"overlay"`
	Loading               AgentLoading        `yaml:"loading"`
	Animations            bool                `yaml:"animations"` // false: static poses, no typing effect
	Bubble                AgentBubble         `yaml:"bubble"`
	WorklogBubbleInFocus  bool                `yaml:"worklog_bubble_in_focus"` // worklog bubbles also in form fokus
	Speech                AgentSpeech         `yaml:"speech"`
	Projects              AgentProjects       `yaml:"projects"`
	Extension             AgentExtension      `yaml:"extension"`
	TLS                   AgentTLS            `yaml:"tls"`
	Ambient               AgentAmbient        `yaml:"ambient"`
	Battery               AgentBattery        `yaml:"battery"`
	Jokes                 AgentJokes          `yaml:"jokes"`
	Privacy               AgentPrivacy        `yaml:"privacy"`
	Spotify               AgentSpotify        `yaml:"spotify"`
	Music                 AgentMusic          `yaml:"music"`
}

// AgentMusic is how the music shows itself (Fase 22d): the now-playing card that appears when a
// song changes ("auto" or "off"), how long it stays (3..15 seconds, longer text scrolls inside
// that time) and whether it shows the cover. "/np" works with the announcement off.
type AgentMusic struct {
	Announce  string `yaml:"announce"`
	NPSeconds int    `yaml:"np_seconds"`
	Artwork   bool   `yaml:"artwork"`
	// HandoffSeconds is the last part of a song in which the next song of the queue of Tunas goes to Spotify (Fase 22g).
	HandoffSeconds int `yaml:"handoff_seconds"`
	// WhenEmpty is what happens when the queue of Tunas is empty and the song ends: "stop" or "continue" (what Spotify plays next).
	WhenEmpty string `yaml:"when_empty"`
	// Mode is "app" (default: Tunas controls the Spotify app through the Web API) or "browser" (the SDK in a window of Edge).
	Mode string `yaml:"mode"`
}

// AgentSpotify is the local Spotify setting (Fase 22). The Client ID is not a secret, but it
// lives in the local config and not in the code or git. The player (a hidden Edge window) is
// closed after IdleCloseMin minutes without music.
type AgentSpotify struct {
	ClientID     string `yaml:"client_id"`
	IdleCloseMin int    `yaml:"idle_close_min"`
}

// AgentAmbient limits the bubbles nobody asked for (Fase 12a): a daily budget,
// quiet hours and do-not-disturb. The budget level itself (/cerewet) comes
// from the server.
type AgentAmbient struct {
	QuietStart string `yaml:"quiet_start"` // HH:MM, no ambient bubbles from here ...
	QuietEnd   string `yaml:"quiet_end"`   // ... until here (may cross midnight)
	BudgetLow  int    `yaml:"budget_low"`  // bubbles per day for /cerewet rendah
	BudgetMid  int    `yaml:"budget_mid"`  // ... sedang (default)
	BudgetHigh int    `yaml:"budget_high"` // ... tinggi
	// DNDApps hold ambient bubbles while one is the active app. A ":slideshow"
	// suffix means only while Windows reports a full-screen or presentation state.
	DNDApps []string `yaml:"dnd_apps"`
	// ReminderHoldMinutes is how long a due reminder waits during do-not-disturb.
	ReminderHoldMinutes int `yaml:"reminder_hold_minutes"`
}

// AgentJokes is the daily joke on the laptop (Fase 14b). The mode (jokes.mode) comes
// from the server; nothing of a joke is stored here.
type AgentJokes struct {
	MaxPerDay  int `yaml:"max_per_day"`  // jokes shown per day (the count is in memory only)
	ClickOneIn int `yaml:"click_one_in"` // a click on the character brings a joke 1 time in this many
}

func (j AgentJokes) validate() []error {
	var errs []error
	if j.MaxPerDay < 1 || j.MaxPerDay > 50 {
		errs = append(errs, errors.New("jokes.max_per_day must be 1..50"))
	}
	if j.ClickOneIn < 1 || j.ClickOneIn > 100 {
		errs = append(errs, errors.New("jokes.click_one_in must be 1..100"))
	}
	return errs
}

// AgentBattery is the low-battery warning (Fase 12e). It only reads this laptop's
// own power state; nothing is sent to the server.
type AgentBattery struct {
	Enabled         bool `yaml:"enabled"`
	WarnPercent     int  `yaml:"warn_percent"`     // first warning at or below this, on battery
	CriticalPercent int  `yaml:"critical_percent"` // second warning at or below this
	GapMinutes      int  `yaml:"gap_minutes"`      // at least this long between two warnings
}

// DefaultExtensionID is the id of the extension in this repository's
// extension/ folder (its manifest carries a fixed key, so the id does not
// depend on where it is loaded from).
const DefaultExtensionID = "icagoakbnkjjclfoabcpdbbdfimnojec"

// AgentExtension configures the local bridge for the browser extension
// (Fase 8c). The bridge only runs while "Catat domain situs" is on.
type AgentExtension struct {
	Port     int      `yaml:"port"`     // 127.0.0.1:<port>
	IDs      []string `yaml:"ids"`      // extension ids allowed to call the bridge
	Browsers []string `yaml:"browsers"` // processes whose active tab counts
}

// AgentProjects lists the editors whose window title may be read (in memory
// only) to find the project name. Recording itself is off until the owner
// turns it on in the tray (Fase 8f).
type AgentProjects struct {
	Editors []projects.Editor `yaml:"editors"`
}

// AgentSpeech sets the "bicara" gesture: an answer is typed out over
// len(text) × ms_per_char, kept between min_seconds and max_seconds.
type AgentSpeech struct {
	MsPerChar  int     `yaml:"ms_per_char"`
	MinSeconds float64 `yaml:"min_seconds"`
	MaxSeconds float64 `yaml:"max_seconds"`
}

// AgentBubble configures the chat bubble.
type AgentBubble struct {
	IdleCloseSeconds int `yaml:"idle_close_seconds"` // close an open bubble after this long without activity
}

// AgentLoading sets when the bubble's waiting texts change.
type AgentLoading struct {
	SlowAfterSeconds     int    `yaml:"slow_after_seconds"`      // "mikir" → "mikir lama"
	VerySlowAfterSeconds int    `yaml:"very_slow_after_seconds"` // → "sangat lama" (Esc to cancel)
	Style                string `yaml:"style"`                   // dots (default), text (the sentences, as before) or both
}

// AgentForms holds form state-machine thresholds.
type AgentForms struct {
	TegurAfterMinutes      int `yaml:"tegur_after_minutes"`
	TegurCooldownMinutes   int `yaml:"tegur_cooldown_minutes"`
	TidurAfterIdleMinutes  int `yaml:"tidur_after_idle_minutes"`
	SenangSeconds          int `yaml:"senang_seconds"`
	TaskDoneWindowSeconds  int `yaml:"task_done_window_seconds"`
	IdleMotionMinMinutes   int `yaml:"idle_motion_min_minutes"`
	IdleMotionMaxMinutes   int `yaml:"idle_motion_max_minutes"`
	ReminderDisplaySeconds int `yaml:"reminder_display_seconds"`
	TegurDisplaySeconds    int `yaml:"tegur_display_seconds"` // unused since the nudge asks a question; kept so old files load

	// Fase 14a: the drowsy face (ngantuk) and the coffee break (ngopi).
	NgantukAfterIdleMinutes int `yaml:"ngantuk_after_idle_minutes"` // idle before ngantuk (before tidur)
	NightFromHour           int `yaml:"night_from_hour"`            // local hour the night starts
	NightToHour             int `yaml:"night_to_hour"`              // local hour the night ends
	NgopiMinutes            int `yaml:"ngopi_minutes"`              // the break after a finished focus session

	// The distraction nudge (Fase 8c). 0 for after/cooldown = use the old
	// tegur_after_minutes / tegur_cooldown_minutes (an alias).
	DistractAfterMinutes    int `yaml:"distract_after_minutes"`
	DistractCooldownMinutes int `yaml:"distract_cooldown_minutes"`
	DistractSnoozeMinutes   int `yaml:"distract_snooze_minutes"`
	DistractMaxPerDay       int `yaml:"distract_max_per_day"`
}

// AgentOverlay configures the on-screen character (Phase 4).
type AgentOverlay struct {
	Enabled bool   `yaml:"enabled"`
	Corner  string `yaml:"corner"` // bottom-right | bottom-left | top-right | top-left
	Monitor int    `yaml:"monitor"`
	MarginX int    `yaml:"margin_x"`
	MarginY int    `yaml:"margin_y"`
}

// Valid categories for app_categories.
var validCategories = map[string]bool{"work": true, "browse": true, "distract": true, "other": true}

// DefaultAgent returns the default agent config.
func DefaultAgent() *Agent {
	return &Agent{
		ServerURL:             "https://tunas.ardwiinoo.my.id",
		SampleIntervalSeconds: 10,
		FlushIntervalSeconds:  60,
		IdleThresholdSeconds:  120,
		AppCategories: map[string][]string{
			"work":     {"Code.exe", "WindowsTerminal.exe", "idea64.exe", "GitHubDesktop.exe"},
			"browse":   {"chrome.exe", "msedge.exe", "firefox.exe"},
			"distract": {"Discord.exe", "Spotify.exe"},
		},
		Forms: AgentForms{
			TegurAfterMinutes:      30,
			TegurCooldownMinutes:   45,
			TidurAfterIdleMinutes:  10,
			SenangSeconds:          5,
			TaskDoneWindowSeconds:  10,
			IdleMotionMinMinutes:   3,
			IdleMotionMaxMinutes:   7,
			ReminderDisplaySeconds: 15,
			TegurDisplaySeconds:    10,
			DistractSnoozeMinutes:  90,
			DistractMaxPerDay:      4,

			NgantukAfterIdleMinutes: 5,
			NightFromHour:           22,
			NightToHour:             5,
			NgopiMinutes:            5,
		},
		Overlay:    AgentOverlay{Enabled: true, Corner: "bottom-right", MarginX: 24, MarginY: 24},
		Loading:    AgentLoading{SlowAfterSeconds: 3, VerySlowAfterSeconds: 8, Style: "dots"},
		Animations: true,
		Bubble:     AgentBubble{IdleCloseSeconds: 60},
		Speech:     AgentSpeech{MsPerChar: 40, MinSeconds: 2, MaxSeconds: 8},
		Projects:   AgentProjects{Editors: projects.DefaultEditors()},
		Battery:    AgentBattery{Enabled: true, WarnPercent: 20, CriticalPercent: 10, GapMinutes: 30},
		Jokes:      AgentJokes{MaxPerDay: 8, ClickOneIn: 4},
		Privacy:    DefaultPrivacy(),
		Spotify:    AgentSpotify{IdleCloseMin: 15},
		Music:      AgentMusic{Announce: "auto", NPSeconds: 6, Artwork: true, HandoffSeconds: 12, WhenEmpty: "stop", Mode: "app"},
		Ambient: AgentAmbient{QuietStart: "22:00", QuietEnd: "06:00", BudgetLow: 3, BudgetMid: 8, BudgetHigh: 15,
			DNDApps:             []string{"Zoom.exe", "Teams.exe", "ms-teams.exe", "Webex.exe", "CiscoCollabHost.exe", "obs64.exe", "obs32.exe", "POWERPNT.EXE:slideshow"},
			ReminderHoldMinutes: 30},
		Extension: AgentExtension{Port: 47821, IDs: []string{DefaultExtensionID},
			Browsers: []string{"chrome.exe", "msedge.exe", "brave.exe", "vivaldi.exe", "opera.exe"}},
	}
}

// LoadAgentFile reads and validates an agent YAML file. Missing fields keep defaults.
func LoadAgentFile(path string) (*Agent, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseAgent(b)
}

// ParseAgent parses agent YAML on top of defaults and validates it.
func ParseAgent(b []byte) (*Agent, error) {
	c := DefaultAgent()
	defCats := c.AppCategories
	c.AppCategories = nil // user mapping replaces (not merges) the default
	if err := yaml.Unmarshal(b, c); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	if len(c.AppCategories) == 0 {
		c.AppCategories = defCats
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	return c, nil
}

// Validate checks value ranges. Errors never include the device token.
func (c *Agent) Validate() error {
	var errs []error
	if id := c.Spotify.ClientID; id != "" && !validClientID(id) {
		errs = append(errs, errors.New("spotify.client_id must be 32 hex characters"))
	}
	if m := c.Spotify.IdleCloseMin; m < 1 || m > 240 {
		errs = append(errs, errors.New("spotify.idle_close_min must be 1..240"))
	}
	if a := c.Music.Announce; a != "auto" && a != "off" {
		errs = append(errs, errors.New("music.announce must be auto or off"))
	}
	if n := c.Music.NPSeconds; n < 3 || n > 15 {
		errs = append(errs, errors.New("music.np_seconds must be 3..15"))
	}
	if n := c.Music.HandoffSeconds; n < 3 || n > 60 {
		errs = append(errs, errors.New("music.handoff_seconds must be 3..60"))
	}
	if m := c.Music.Mode; m != "app" && m != "browser" {
		errs = append(errs, errors.New("music.mode must be app or browser"))
	}
	if w := c.Music.WhenEmpty; w != "stop" && w != "continue" {
		errs = append(errs, errors.New("music.when_empty must be stop or continue"))
	}
	if err := ValidateServerURL(c.ServerURL); err != nil {
		errs = append(errs, err)
	}
	if _, err := projects.NewExtractor(c.Projects.Editors); err != nil {
		errs = append(errs, err)
	}
	if p := c.Extension.Port; p < 1024 || p > 65535 {
		errs = append(errs, errors.New("extension.port must be 1024..65535"))
	}
	for _, id := range c.Extension.IDs {
		if len(id) != 32 || strings.Trim(id, "abcdefghijklmnop") != "" {
			errs = append(errs, errors.New("extension.ids: an id is 32 letters a-p"))
		}
	}
	if c.StoreTitles {
		errs = append(errs, errors.New("store_titles must be false: window titles are never collected"))
	}
	pos := func(name string, v int) {
		if v <= 0 {
			errs = append(errs, fmt.Errorf("%s must be > 0", name))
		}
	}
	pos("sample_interval_seconds", c.SampleIntervalSeconds)
	pos("flush_interval_seconds", c.FlushIntervalSeconds)
	pos("idle_threshold_seconds", c.IdleThresholdSeconds)
	pos("forms.tegur_after_minutes", c.Forms.TegurAfterMinutes)
	pos("forms.tidur_after_idle_minutes", c.Forms.TidurAfterIdleMinutes)
	pos("forms.senang_seconds", c.Forms.SenangSeconds)
	pos("forms.idle_motion_min_minutes", c.Forms.IdleMotionMinMinutes)
	for name, v := range map[string]int{"forms.distract_after_minutes": c.Forms.DistractAfterMinutes, "forms.distract_cooldown_minutes": c.Forms.DistractCooldownMinutes} {
		if v < 0 {
			errs = append(errs, fmt.Errorf("%s must be >= 0", name))
		}
	}
	pos("forms.distract_snooze_minutes", c.Forms.DistractSnoozeMinutes)
	pos("forms.ngantuk_after_idle_minutes", c.Forms.NgantukAfterIdleMinutes)
	pos("forms.ngopi_minutes", c.Forms.NgopiMinutes)
	for name, v := range map[string]int{"forms.night_from_hour": c.Forms.NightFromHour, "forms.night_to_hour": c.Forms.NightToHour} {
		if v < 0 || v > 23 {
			errs = append(errs, fmt.Errorf("%s must be 0..23", name))
		}
	}
	pos("forms.distract_max_per_day", c.Forms.DistractMaxPerDay)
	if c.Forms.TegurCooldownMinutes < 0 {
		errs = append(errs, errors.New("forms.tegur_cooldown_minutes must be >= 0"))
	}
	if c.Forms.IdleMotionMaxMinutes < c.Forms.IdleMotionMinMinutes {
		errs = append(errs, errors.New("forms.idle_motion_max_minutes must be >= idle_motion_min_minutes"))
	}
	for cat := range c.AppCategories {
		if !validCategories[cat] {
			errs = append(errs, fmt.Errorf("app_categories: unknown category %q", cat))
		}
	}
	switch c.Overlay.Corner {
	case "bottom-right", "bottom-left", "top-right", "top-left":
	default:
		errs = append(errs, fmt.Errorf("overlay.corner %q invalid", c.Overlay.Corner))
	}
	if l := c.Loading; l.SlowAfterSeconds < 1 || l.VerySlowAfterSeconds <= l.SlowAfterSeconds || l.VerySlowAfterSeconds > 30 {
		errs = append(errs, errors.New("loading: need 1 <= slow_after_seconds < very_slow_after_seconds <= 30"))
	}
	errs = append(errs, c.Privacy.validate()...)
	switch c.Loading.Style {
	case "dots", "text", "both":
	default:
		errs = append(errs, fmt.Errorf("loading.style %q invalid (use dots, text or both)", c.Loading.Style))
	}
	if sp := c.Speech; sp.MsPerChar < 5 || sp.MsPerChar > 500 || sp.MinSeconds <= 0 || sp.MaxSeconds < sp.MinSeconds || sp.MaxSeconds > 30 {
		errs = append(errs, errors.New("speech: need 5 <= ms_per_char <= 500 and 0 < min_seconds <= max_seconds <= 30"))
	}
	if n := c.Bubble.IdleCloseSeconds; n < 10 || n > 600 {
		errs = append(errs, errors.New("bubble.idle_close_seconds must be 10..600"))
	}
	errs = append(errs, c.Ambient.validate()...)
	errs = append(errs, c.Battery.validate()...)
	errs = append(errs, c.Jokes.validate()...)
	return errors.Join(errs...)
}

// DefaultAppSeed is the starting app → category mapping the server stores
// (lower-case names). It covers common editors and terminals; IDEs it does
// not know show up as "?" in /apps and are categorized from Telegram. Names
// of new IDEs are deliberately not guessed.
func DefaultAppSeed() map[string]string {
	out := map[string]string{}
	for cat, apps := range DefaultAgent().AppCategories {
		for _, a := range apps {
			out[strings.ToLower(a)] = cat
		}
	}
	for _, a := range []string{
		"cursor.exe", "windsurf.exe", "code - insiders.exe", "sublime_text.exe", "notepad++.exe", "devenv.exe",
		"rider64.exe", "webstorm64.exe", "pycharm64.exe", "goland64.exe", "clion64.exe", "datagrip64.exe", "studio64.exe",
		"wt.exe", "powershell.exe", "pwsh.exe", "cmd.exe", "mintty.exe", "postman.exe", "dbeaver.exe", "tableplus.exe",
		"githubdesktop.exe", "sourcetree.exe", "docker desktop.exe",
	} {
		out[a] = "work"
	}
	for _, a := range []string{"brave.exe", "opera.exe", "vivaldi.exe", "arc.exe"} {
		out[a] = "browse"
	}
	for _, a := range []string{"discord.exe", "spotify.exe", "steam.exe", "vlc.exe"} {
		out[a] = "distract"
	}
	return out
}

// CategoryOf maps an executable name to its category (case-insensitive), "other" if unmapped.
func (c *Agent) CategoryOf(exe string) string {
	for cat, apps := range c.AppCategories {
		for _, a := range apps {
			if strings.EqualFold(a, exe) {
				return cat
			}
		}
	}
	return "other"
}

// DistractAfter is the distract time in a row before a nudge, in minutes
// (distract_after_minutes, or the old tegur_after_minutes).
func (f AgentForms) DistractAfter() int {
	if f.DistractAfterMinutes > 0 {
		return f.DistractAfterMinutes
	}
	return f.TegurAfterMinutes
}

// DistractCooldown is the time between two nudges, in minutes.
func (f AgentForms) DistractCooldown() int {
	if f.DistractCooldownMinutes > 0 {
		return f.DistractCooldownMinutes
	}
	return f.TegurCooldownMinutes
}

// AgentTLS holds the optional mTLS client certificate (Fase 9c). Both empty:
// no client certificate is sent. ClientKey empty with ClientCert set: the key
// comes from the DPAPI-protected store (tunas-agent.exe --set-client-key).
type AgentTLS struct {
	ClientCert string `yaml:"client_cert"` // PEM file
	ClientKey  string `yaml:"client_key"`  // PEM file (optional, see above)
}

func (a AgentAmbient) validate() []error {
	var errs []error
	for name, v := range map[string]string{"ambient.quiet_start": a.QuietStart, "ambient.quiet_end": a.QuietEnd} {
		if _, err := time.Parse("15:04", v); err != nil {
			errs = append(errs, fmt.Errorf("%s must be HH:MM", name))
		}
	}
	if a.QuietStart == a.QuietEnd {
		errs = append(errs, errors.New("ambient.quiet_start and quiet_end must differ"))
	}
	if !(1 <= a.BudgetLow && a.BudgetLow <= a.BudgetMid && a.BudgetMid <= a.BudgetHigh && a.BudgetHigh <= 50) {
		errs = append(errs, errors.New("ambient: need 1 <= budget_low <= budget_mid <= budget_high <= 50"))
	}
	if a.ReminderHoldMinutes < 1 || a.ReminderHoldMinutes > 120 {
		errs = append(errs, errors.New("ambient.reminder_hold_minutes must be 1..120"))
	}
	return errs
}

func (b AgentBattery) validate() []error {
	var errs []error
	if !(2 <= b.CriticalPercent && b.CriticalPercent < b.WarnPercent && b.WarnPercent <= 50) {
		errs = append(errs, errors.New("battery: need 2 <= critical_percent < warn_percent <= 50"))
	}
	if b.GapMinutes < 1 || b.GapMinutes > 240 {
		errs = append(errs, errors.New("battery.gap_minutes must be 1..240"))
	}
	return errs
}

func validClientID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}
