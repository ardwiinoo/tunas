//go:build windows

package overlay

import (
	"context"
	"errors"
	"log/slog"
	"runtime"
	"sort"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/image/font"
	"golang.org/x/sys/windows"

	"github.com/ardwiinoo/tunas/internal/agent"
	"github.com/ardwiinoo/tunas/internal/config"
	"github.com/ardwiinoo/tunas/internal/forms"
	"github.com/ardwiinoo/tunas/internal/music"
)

// The overlay is a Win32 layered window (WS_EX_LAYERED + UpdateLayeredWindow)
// drawn on the CPU. Fully transparent pixels are click-through by design, so
// only Tunas and the bubble receive the mouse. Ebitengine was dropped because
// transparent windows force OpenGL on Windows (see DECISIONS).

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	shcore   = windows.NewLazySystemDLL("shcore.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	pRegisterClassExW    = user32.NewProc("RegisterClassExW")
	pCreateWindowExW     = user32.NewProc("CreateWindowExW")
	pDefWindowProcW      = user32.NewProc("DefWindowProcW")
	pDestroyWindow       = user32.NewProc("DestroyWindow")
	pShowWindow          = user32.NewProc("ShowWindow")
	pSetWindowPos        = user32.NewProc("SetWindowPos")
	pUpdateLayeredWindow = user32.NewProc("UpdateLayeredWindow")
	pGetDC               = user32.NewProc("GetDC")
	pReleaseDC           = user32.NewProc("ReleaseDC")
	pSetTimer            = user32.NewProc("SetTimer")
	pGetMessageW         = user32.NewProc("GetMessageW")
	pTranslateMessage    = user32.NewProc("TranslateMessage")
	pDispatchMessageW    = user32.NewProc("DispatchMessageW")
	pPostMessageW        = user32.NewProc("PostMessageW")
	pPostQuitMessage     = user32.NewProc("PostQuitMessage")
	pRegisterHotKey      = user32.NewProc("RegisterHotKey")
	pUnregisterHotKey    = user32.NewProc("UnregisterHotKey")
	pSetForegroundWindow = user32.NewProc("SetForegroundWindow")
	pGetAsyncKeyState    = user32.NewProc("GetAsyncKeyState")
	pGetKeyState         = user32.NewProc("GetKeyState")
	pSetCapture          = user32.NewProc("SetCapture")
	pReleaseCapture      = user32.NewProc("ReleaseCapture")
	pSetCursor           = user32.NewProc("SetCursor")
	pLoadCursorW         = user32.NewProc("LoadCursorW")
	pTrackMouseEvent     = user32.NewProc("TrackMouseEvent")
	pGetDoubleClickTime  = user32.NewProc("GetDoubleClickTime")
	pScreenToClient      = user32.NewProc("ScreenToClient")
	pEnumDisplayMonitors = user32.NewProc("EnumDisplayMonitors")
	pGetMonitorInfoW     = user32.NewProc("GetMonitorInfoW")
	pSetDpiAwareness     = user32.NewProc("SetProcessDpiAwarenessContext")
	pCreateCompatibleDC  = gdi32.NewProc("CreateCompatibleDC")
	pCreateDIBSection    = gdi32.NewProc("CreateDIBSection")
	pSelectObject        = gdi32.NewProc("SelectObject")
	pDeleteObject        = gdi32.NewProc("DeleteObject")
	pDeleteDC            = gdi32.NewProc("DeleteDC")
	pGetDpiForMonitor    = shcore.NewProc("GetDpiForMonitor")
	pGetModuleHandleW    = kernel32.NewProc("GetModuleHandleW")
)

const (
	wsPopup          = 0x80000000
	wsExLayered      = 0x00080000
	wsExTopmost      = 0x00000008
	wsExToolWindow   = 0x00000080
	swHide           = 0
	swShowNoActive   = 4
	swShow           = 5
	wmDestroy        = 0x0002
	wmClose          = 0x0010
	wmMouseActivate  = 0x0021
	wmChar           = 0x0102
	wmKeyDown        = 0x0100
	wmMouseWheel     = 0x020A
	wmMouseMove      = 0x0200
	wmSetCursor      = 0x0020
	wmCaptureChanged = 0x0215
	wmMouseLeave     = 0x02A3
	tmeLeave         = 0x2
	idcSizeNWSE      = 32642 // diagonal resize 1 (north-west / south-east)
	idcSizeNESW      = 32643 // diagonal resize 2 (north-east / south-west)
	htClient         = 1
	vkPrior          = 0x21
	vkNext           = 0x22
	vkUp             = 0x26
	vkEscape         = 0x1B
	vkHome           = 0x24
	vkReturn         = 0x0D
	vkShift          = 0x10
	vkControl        = 0x11
	wmDisplayChange  = 0x007E
	wmDpiChanged     = 0x02E0
	vkDown           = 0x28
	wmTimer          = 0x0113
	wmHotkey         = 0x0312
	wmLButtonDown    = 0x0201
	maNoActivate     = 3
	ulwAlpha         = 2
	acSrcAlpha       = 1
	modAlt           = 0x0001
	modNoRepeat      = 0x4000
	vkSpace          = 0x20
	hotkeyID         = 1
	timerID          = 1
	swpNoActivate    = 0x0010
	swpNoSize        = 0x0001
	swpNoMove        = 0x0002
	monitorPrimary   = 1
)

var hwndTopmost = ^uintptr(0) // (HWND)-1

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   uintptr
	Icon       uintptr
	Cursor     uintptr
	Background uintptr
	MenuName   *uint16
	ClassName  *uint16
	IconSm     uintptr
}

type point32 struct{ X, Y int32 }
type size32 struct{ CX, CY int32 }
type rect32 struct{ Left, Top, Right, Bottom int32 }

// monitorInfo is MONITORINFOEXW: the device name tells a monitor from another one
// (an index changes when a monitor is unplugged).
type monitorInfo struct {
	Size    uint32
	Monitor rect32
	Work    rect32
	Flags   uint32
	Device  [32]uint16
}

type bitmapInfoHeader struct {
	Size          uint32
	Width         int32
	Height        int32
	Planes        uint16
	BitCount      uint16
	Compression   uint32
	SizeImage     uint32
	XPelsPerMeter int32
	YPelsPerMeter int32
	ClrUsed       uint32
	ClrImportant  uint32
}

type winMsg struct {
	Hwnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point32
	_       uint32
}

// ChatAPI is the server side of the bubble (agent.Client implements it).
type ChatAPI interface {
	Chat(ctx context.Context, text, form string, history []agent.ChatTurn) (agent.ChatReply, error)
	Confirm(ctx context.Context, id string, yes bool) (string, error)
}

// Overlay is the on-screen character window and the tray icon.
type Overlay struct {
	// Set before Run.
	CharacterOff bool                  // tray only: overlay disabled in config.yaml
	OnPause      func(bool)            // tray "Jeda pelacakan" toggled
	OnProjects   func(bool)            // tray "Catat proyek editor" toggled
	OnDomains    func(bool)            // tray "Catat domain situs" toggled
	OnTegur      func(working bool)    // the owner answered the distraction nudge
	OnChoice     func(kind, id string) // the owner answered a choice bubble (id "" = closed with Esc)
	OnQuit       func()                // tray "Keluar"
	// Music is the Spotify player (Fase 22); nil = no Musik menu.
	Music MusicControl

	// OnClickJoke is called after the owner clicked the character and it reacted: a
	// daily joke may follow (Fase 14b). Called on the UI thread; it must not wait.
	OnClickJoke func(now time.Time)
	LogPath     string       // tray "Buka log" ("" = disabled, e.g. --debug)
	conn        atomic.Int32 // agent.ConnState, set from any goroutine
	visible     atomic.Bool  // mirrors shown for State()

	cfg      config.AgentOverlay
	log      *slog.Logger
	chat     ChatAPI
	renderer Renderer

	formCh  chan forms.Output
	replyCh chan chatResult

	// UI-thread state
	ctx       context.Context
	hwnd      uintptr
	p         Presenter
	shown     bool
	scale     float64
	canvas    *Canvas
	face      font.Face
	measure   func(string) float64
	scene     Scene
	sceneText string
	formStart time.Time
	motionAt  time.Time
	pos       point32
	memDC     uintptr
	dib       uintptr
	bits      []byte
	surrogate uint16

	reqCancel context.CancelFunc // cancels the in-flight chat/confirm (Esc)
	clipText  string             // the clipboard paste waiting for Enter/Esc
	clipCount int
	visibleMs uintptr // timer period while visible

	// tray and worklog
	tray         TrayOptions
	charHidden   bool // tray "Sembunyikan karakter": no unasked bubbles
	wlCh         chan agent.WorklogEvent
	wlResCh      chan worklogResult
	wlQueue      atomic.Int32
	petOn        atomic.Bool  // the watering game is on (set by the agent)
	petStage     atomic.Int32 // its growth stage 1..6
	waterCh      chan struct{}
	imgCh        chan jokeImgMsg // pictures of a joke waiting for the UI thread (Fase 14b)
	jokeImg      JokeImage       // the picture that is up (UI thread only); the now-playing card is one too
	mc           *MusicCard      // the music card that is up (UI thread only; Fase 22e)
	muCh         chan muResult   // finished requests of the music card
	mcCover      *ImageCard      // its cover picture
	mcCoverURL   string          // the address that picture is for (never logged)
	mcTitle      string          // the song the queue was read for (memory only)
	mcQueue      []MusicRow      // the queue shown on it
	mcNote       string
	mcSig        string // what was drawn last (a change draws it again)
	mcTickAt     time.Time
	mcQueueAt    time.Time
	mcGate       ActionGate  // one click, one action
	nowCh        chan nowMsg // now-playing cards waiting for the UI thread (Fase 22d)
	nowPendSince time.Time
	nowPend      *nowMsg // a forced card (/np) waiting for the bubble in front of it to end

	// Fase 15: the bubble size and the window around the character (UI thread only)
	anchor        Anchor     // where the character sits (the one place that knows the corner)
	plan          WinPlan    // the window size, and when it goes back to the basic size
	winW, winH    int        // the window now, logical px
	workW, workH  int        // the monitor's work area, logical px
	workL, workT  int32      // its top left, device px
	bsize         BubbleSize // the size the owner chose
	sizeLoaded    bool
	hover         Hover
	drag          *Drag
	lastGripClick time.Time
	// LoadBubbleSize and SaveBubbleSize keep the size in the agent's buffer (not on the server).
	LoadBubbleSize func() string
	SaveBubbleSize func(string)

	// Fase 19: where the owner put the character
	LoadCharPos func() string // the saved position ("" = none)
	SaveCharPos func(string)  // "" clears it
	charPos     *CharPos      // nil = the corner of overlay.corner
	posLoaded   bool
	usePos      bool       // the monitor of charPos exists: the position counts
	monName     string     // the device name of the monitor the window is on
	below       bool       // the bubble is below the character
	charIn      Rect       // the character's box in the window
	gate        Gate       // one drag at a time: the grip or the character
	mdrag       *CharDrag  // the character is being dragged
	posBefore   *CharPos   // the position before the drag (Esc goes back to it)
	pressTaken  bool       // the press on the character answered a choice bubble: it is no click later
	keyMove     *KeyMove   // the keyboard mode
	lcal        *lcalState // "Atur daftar chat…" is on
	// WaterFn waters Tunas (the agent); nil = no game.
	WaterFn func()

	// Fase 21: the privacy curtain over chat apps. The choices of the owner and the pause are
	// kept in the agent's buffer (not on the server).
	LoadPrivacyPrefs  func() string
	SavePrivacyPrefs  func(string)
	LoadPrivacyPaused func() bool
	SavePrivacyPaused func(bool)
	privCfg           config.AgentPrivacy
	privPrefs         PrivacyPrefs
	priv              *Privacy
	ph                *privHost
	privHotkeyOK      bool

	// worklog calendar card (nil = closed)
	cal   *Calendar
	calCh chan calResult

	tegurCh      chan string     // distraction nudges waiting for the UI thread
	choiceCh     chan ChoiceAsk  // choice questions waiting for the UI thread
	choiceWait   []pendingChoice // questions the bubble was too busy for, retried until they expire
	chatCh       chan string     // texts to open the chat box with
	lastIdleDraw time.Time       // when the lone idle character was last drawn
	lastWait     State           // the waiting phase drawn last (the still circles are redrawn only when it changes)
	// Eco says that animations should rest (full screen, locked screen,
	// battery saver); set by the agent, nil = never. eco is its last answer.
	Eco        func() bool
	eco        bool
	ecoChecked time.Time
	// FocusProgress says how far a running focus session is (set by the agent); nil = no timer.
	FocusProgress func(now time.Time) (float64, bool)
	sayCh         chan sayMsg // short text bubbles (greetings)

	// tray (UI thread)
	paused     bool
	trayIcon   uintptr
	trayShown  int
	trayPaused bool
	trayDND    string // the do-not-disturb end shown in the tray ("" = off)
}

// SetConn updates the tray status colour (safe from any goroutine).
func (o *Overlay) SetConn(s agent.ConnState) { o.conn.Store(int32(s)) }

// State is "off" (tray only), "visible" or "hidden"; safe from any goroutine.
func (o *Overlay) State() string {
	switch {
	case o.CharacterOff:
		return "off"
	case o.visible.Load():
		return "visible"
	}
	return "hidden"
}

var theOverlay *Overlay // the window procedure needs a global

// New creates the overlay. Run must be called on the main goroutine.
func New(cfg config.AgentOverlay, chat ChatAPI, log *slog.Logger) (*Overlay, error) {
	mf, err := NewFace(fontSize)
	if err != nil {
		return nil, err
	}
	return &Overlay{
		cfg: cfg, log: log, chat: chat, renderer: Procedural{},
		formCh: make(chan forms.Output, 8), replyCh: make(chan chatResult, 1),
		wlCh: make(chan agent.WorklogEvent, 4), wlResCh: make(chan worklogResult, 1), calCh: make(chan calResult, 4), tegurCh: make(chan string, 2), choiceCh: make(chan ChoiceAsk, 4), chatCh: make(chan string, 2), sayCh: make(chan sayMsg, 2), waterCh: make(chan struct{}, 2), imgCh: make(chan jokeImgMsg, 1), nowCh: make(chan nowMsg, 1), muCh: make(chan muResult, 8),
		measure: Measurer(mf), scale: 1, visibleMs: visibleTick,
	}, nil
}

// Configure sets the loading behaviour (call before Run). Without
// animations the window redraws at the hidden rate even when visible.
func (o *Overlay) Configure(slowAfter, verySlowAfter time.Duration, animations bool, lines LoadingLines, style LoadingStyle) {
	o.p.SlowAfter, o.p.VerySlowAfter, o.p.NoAnimations, o.p.Lines, o.p.Style = slowAfter, verySlowAfter, !animations, lines, style
	if !animations {
		o.visibleMs = hiddenTick
	}
}

// ConfigureSpeech sets the bicara gesture (config.yaml speech.*; call before Run).
func (o *Overlay) ConfigureSpeech(msPerChar, minSpeech, maxSpeech time.Duration) {
	o.p.SpeechMsPerChar, o.p.SpeechMin, o.p.SpeechMax = msPerChar, minSpeech, maxSpeech
}

// SetIdleClose sets how long an open bubble waits for activity (call before Run).
func (o *Overlay) SetIdleClose(d time.Duration) { o.p.IdleClose = d }

// startCall makes the context for a chat/confirm request; Esc cancels it.
func (o *Overlay) startCall() (context.Context, context.CancelFunc) {
	if o.reqCancel != nil {
		o.reqCancel()
	}
	ctx, cancel := context.WithTimeout(o.ctx, chatTimeout)
	o.reqCancel = cancel
	return ctx, cancel
}

// chatResult is the outcome of one chat or confirm call.
type chatResult struct {
	req       int // presenter request id; results for an older id are dropped
	reply     string
	confirmID string         // a proposal waiting for Enter/Esc
	search    bool           // a web-search answer
	sources   []string       // site names shown after the text
	fail      agent.ChatFail // "" on success
}

const (
	chatTimeout  = 25 * time.Second // the server gives up on the LLM after ~20 s
	fontSize     = 14
	defaultClass = "TunasOverlay"
)

// Notify passes a new form output to the overlay (safe from any goroutine).
func (o *Overlay) Notify(out forms.Output) {
	if o.CharacterOff {
		return
	}
	select {
	case o.formCh <- out:
	default:
	}
}

// Run creates the window and pumps messages until ctx is cancelled.
func (o *Overlay) Run(ctx context.Context) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	o.ctx = ctx
	theOverlay = o

	pSetDpiAwareness.Call(^uintptr(3)) //nolint:errcheck // PER_MONITOR_AWARE_V2 (-4)

	inst, _, _ := pGetModuleHandleW.Call(0)
	cls, _ := windows.UTF16PtrFromString(defaultClass)
	title, _ := windows.UTF16PtrFromString("Tunas")
	wc := wndClassEx{WndProc: windows.NewCallback(wndProc), Instance: inst, ClassName: cls}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if r, _, err := pRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		return errors.New("RegisterClassEx: " + err.Error())
	}
	hwnd, _, err := pCreateWindowExW.Call(wsExLayered|wsExTopmost|wsExToolWindow,
		uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(title)), wsPopup,
		0, 0, WindowW, WindowH, 0, 0, inst, 0)
	if hwnd == 0 {
		return errors.New("CreateWindowEx: " + err.Error())
	}
	o.hwnd = hwnd
	defer o.freeDIB()

	o.trayInit()
	defer o.trayRemove()
	o.privStart()
	defer o.privStop()
	if o.CharacterOff {
		o.log.Info("overlay disabled in config: tray icon only")
	} else if r, _, err := pRegisterHotKey.Call(hwnd, hotkeyID, modAlt|modNoRepeat, vkSpace); r == 0 {
		o.log.Warn("hotkey Alt+Space unavailable (used by another app?)", "err", err.Error())
	} else {
		defer pUnregisterHotKey.Call(hwnd, hotkeyID) //nolint:errcheck
	}
	pSetTimer.Call(hwnd, timerID, hiddenTick, 0) //nolint:errcheck
	o.offerAutostart(time.Now())

	go func() {
		<-ctx.Done()
		pPostMessageW.Call(hwnd, wmClose, 0, 0) //nolint:errcheck
	}()

	var m winMsg
	for {
		r, _, _ := pGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			return nil
		}
		pTranslateMessage.Call(uintptr(unsafe.Pointer(&m))) //nolint:errcheck
		pDispatchMessageW.Call(uintptr(unsafe.Pointer(&m))) //nolint:errcheck
	}
}

func wndProc(hwnd, msg, wp, lp uintptr) uintptr {
	o := theOverlay
	if o == nil || hwnd != o.hwnd {
		r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
		return r
	}
	now := time.Now()
	switch msg {
	case wmTimer:
		switch wp {
		case privTimerID:
			o.privTick(now)
		case privAddTimerID:
			o.privLearn(now)
		default:
			o.tick(now)
		}
		return 0
	case wmDisplayChange, wmDpiChanged: // a screen changed: the character goes where its saved position says
		o.place()
		o.sceneText = "\x00"
		o.sync(now)
		return 0
	case wmHotkey:
		if wp == privHotkeyID {
			o.privHotkey(now)
			return 0
		}
		if o.jokeImg.Active() { // the hotkey closes a joke picture
			o.jokeImg.Close()
			o.sync(now)
			return 0
		}
		if o.mc != nil { // the hotkey closes the music card
			o.closeMusic(now)
			return 0
		}
		if o.cal != nil { // the hotkey closes the calendar
			o.closeCalendar(now)
			return 0
		}
		if o.p.State == Confirm { // hotkey on a proposal = Batal
			o.decline(now)
		} else {
			o.p.OnHotkey(now)
		}
		o.sync(now)
		if o.p.KeysWanted() {
			pSetForegroundWindow.Call(hwnd) //nolint:errcheck
		}
		return 0
	case wmChar:
		o.onChar(uint16(wp), lp&(1<<30) != 0, now) // bit 30: the key was already down (auto-repeat)
		return 0
	case wmKeyDown:
		if o.keyMove != nil { // the keyboard mode of moving the character
			o.moveKeyDown(wp, now)
			return 0
		}
		if o.lcal != nil {
			o.lcalKeyDown(wp, now)
			return 0
		}
		if o.mc != nil {
			o.musicKeyDown(wp, lp&(1<<30) != 0, now)
			return 0
		}
		if o.cal != nil {
			o.calKeyDown(wp, now)
			return 0
		}
		if o.p.KeysWanted() {
			switch wp {
			case vkUp:
				o.p.ScrollBy(1)
			case vkDown:
				o.p.ScrollBy(-1)
			case vkPrior:
				o.p.ScrollBy(o.scene.RowCount() - 1)
			case vkNext:
				o.p.ScrollBy(-(o.scene.RowCount() - 1))
			}
			o.sync(now)
		}
	case wmMouseWheel:
		if o.mc != nil {
			o.mc.Wheel(int(int16(wp>>16)) / 120)
			o.mcSig = ""
			o.sync(now)
			return 0
		}
		if o.p.Visible() {
			o.p.ScrollBy(int(int16(wp>>16)) / 120 * 3)
			o.sync(now)
			return 0
		}
	case wmMouseMove:
		if o.mc != nil {
			if o.mc.Dragging() {
				o.musicDrag(lp, now)
			} else if x, y := o.musicPointer(lp); o.mc.Hover(x, y) { // the × of the row under the pointer shows
				o.mcSig = ""
				o.render(now)
			}
			return 0
		}
		o.mouseMove(lp, now)
		return 0
	case wmMouseLeave:
		if o.hover.Leave() {
			o.sync(now)
		}
		return 0
	case wmSetCursor:
		if lp&0xFFFF == htClient && o.gripUnderCursor() {
			id := uintptr(idcSizeNESW) // a character on the left: the grip is at the top right
			if o.anchor.Right() {
				id = idcSizeNWSE // a character on the right: the grip is at the top left
			}
			cur, _, _ := pLoadCursorW.Call(0, id)
			pSetCursor.Call(cur) //nolint:errcheck
			return 1
		}
	case wmCaptureChanged:
		if o.drag != nil { // capture was taken away: the drag ends where it is
			o.endDrag(now, false)
		}
		if o.mdrag != nil {
			o.endMove(now, false)
		}
		return 0
	case wmLButtonUp:
		if o.mc != nil {
			o.musicClickUp(lp, now)
			pReleaseCapture.Call() //nolint:errcheck
			return 0
		}
		if o.drag != nil {
			o.endDrag(now, true)
			return 0
		}
		if o.mdrag != nil { // the press on the character ends: a drag, or a click (the reaction comes now)
			o.endMove(now, true)
			return 0
		}
	case wmLButtonDown:
		if o.mc != nil { // a click on the music card: its buttons, the rows, the bars
			o.musicClick(lp, now)
			if o.mc != nil && o.mc.Dragging() {
				pSetCapture.Call(hwnd) //nolint:errcheck // the volume bar is dragged outside the card too
			}
			return 0
		}
		if o.cal == nil && !o.jokeImg.Active() && o.clickHit(lp) == HitGrip { // the grip: a drag, or a click that does nothing
			o.beginDrag(now)
			return 0
		}
		if o.jokeImg.Active() { // a click closes a joke picture
			o.jokeImg.Close()
			o.sync(now)
			return 0
		}
		if o.cal != nil {
			return 0 // the card is closed with Esc or the hotkey, not by a stray click
		}
		taken := o.p.FocusWorklog(now) || o.p.FocusTegur(now) || o.p.FocusChoice(now) // a click answers the worklog or nudge bubble: keys work now
		if taken {
			pSetForegroundWindow.Call(hwnd) //nolint:errcheck
		}
		if hit := o.clickHit(lp); hit == HitChar && o.canDragChar() && o.gate.Begin(DragMove) {
			o.beginMove(now, taken) // a drag, or a click: which one is known when the button goes up
			return 0
		}
		if !taken {
			if o.clickHit(lp) == HitChar && o.p.CanReact() {
				o.charClick(now)
			} else {
				o.p.Dismiss(now)
			}
		}
		o.sync(now)
		return 0
	case wmRButtonUp:
		if o.cal == nil && o.clickHit(lp) == HitChar {
			o.quickMenu()
		}
		return 0
	case wmMouseActivate:
		if !o.p.KeysWanted() && o.cal == nil && o.mc == nil && o.keyMove == nil && o.lcal == nil {
			return maNoActivate // clicking Tunas must not steal focus
		}
	case wmTray:
		if m := lp & 0xFFFF; m == wmRButtonUp || m == wmLButtonUp {
			o.trayMenu()
		}
		return 0
	case wmClose:
		pDestroyWindow.Call(hwnd) //nolint:errcheck
		return 0
	case wmDestroy:
		pPostQuitMessage.Call(0) //nolint:errcheck
		return 0
	}
	if taskbarCreated != 0 && msg == taskbarCreated {
		o.trayUpdate(nimAdd) // Explorer restarted
		return 0
	}
	r, _, _ := pDefWindowProcW.Call(hwnd, msg, wp, lp)
	return r
}

func (o *Overlay) onChar(u uint16, repeat bool, now time.Time) {
	if o.mc != nil {
		o.musicChar(u, repeat, now)
		return
	}
	if o.cal != nil {
		o.calChar(u, now)
		return
	}
	if u == 0x16 && o.p.Typing() { // Ctrl+V: paste, keeping the lines of a worklog
		if text, err := readClipboard(); err == nil {
			o.p.Paste(text, now)
			o.sync(now)
		}
		return
	}
	if o.p.State == ChoiceWait {
		if kind, id, ok := o.p.ChoiceKey(rune(u), now); ok && o.OnChoice != nil {
			o.OnChoice(kind, id)
		}
		o.sync(now)
		return
	}
	if o.p.State == TegurAsk {
		if ans := o.p.TegurKey(rune(u), now); ans != TegurNone && o.OnTegur != nil {
			o.OnTegur(ans == TegurWorking)
		}
		o.sync(now)
		return
	}
	if o.worklogChar(u, now) {
		o.sync(now)
		return
	}
	if o.p.State == Confirm && o.isLocal() && (u == 0x0D || u == 0x1B) {
		o.localConfirm(u == 0x0D, now)
		o.sync(now)
		return
	}
	switch {
	case o.p.Waiting():
		if u == 0x1B && o.p.CancelWait(now) { // Esc: give up on the request
			if o.reqCancel != nil {
				o.reqCancel()
			}
			o.log.Info("chat cancelled with Esc")
		}
		o.sync(now)
		return
	case o.p.State == Reply && !o.p.Conversing():
		if u == 0x0D { // Enter while the answer is typed out: show it all
			o.p.SkipReveal(now)
			o.sync(now)
			return
		}
	}
	if o.p.State == Confirm {
		switch u {
		case 0x0D: // Enter = Ya: save, then show what really happened
			if id := o.p.Accept(now); id != "" {
				ctx, cancel := o.startCall()
				go o.answer(ctx, cancel, o.p.Req(), id, true)
			}
		case 0x1B: // Esc = Batal
			o.decline(now)
		}
		o.sync(now)
		return
	}
	if !o.p.Typing() {
		return
	}
	switch {
	case u == 0x08:
		o.p.Backspace(now)
	case u == 0x0D:
		if IsMusicCommand(o.p.Draft) { // /music opens the music card
			o.p.Draft = ""
			o.p.CancelInput(now)
			o.openMusic(now)
			return
		}
		if IsCalCommand(o.p.Draft) { // /cal opens the calendar card
			o.p.Draft = ""
			o.p.CancelInput(now)
			o.openCalendar(now)
			return
		}
		if text := o.p.Submit(now); text != "" {
			ctx, cancel := o.startCall()
			go o.ask(ctx, cancel, o.p.Req(), text, o.p.Form, o.p.Context())
		}
	case u == 0x1B:
		o.p.CancelInput(now)
	case utf16.IsSurrogate(rune(u)) && o.surrogate == 0:
		o.surrogate = u
		return
	case o.surrogate != 0:
		o.p.Type([]rune{utf16.DecodeRune(rune(o.surrogate), rune(u))}, now)
		o.surrogate = 0
	default:
		o.p.Type([]rune{rune(u)}, now)
	}
	o.sync(now)
}

// ask runs one chat call off the UI thread. The presenter locks input while
// waiting, so at most one call is in flight.
func (o *Overlay) ask(ctx context.Context, cancel context.CancelFunc, req int, text string, f forms.Form, history []agent.ChatTurn) {
	defer cancel()
	start := time.Now()
	if cmd, args, ok := SlashCommand(text); ok && music.IsSlash(cmd) {
		reply := "Musik belum diatur: isi spotify.client_id di config agen (lihat DEPLOY)."
		if o.Music != nil {
			o.log.Info("music command", "cmd", cmd) // the name only: never the arguments
			reply = o.Music.Slash(ctx, cmd, args)   // never goes to the LLM: a search text is not sent anywhere but Spotify
			if cmd == "np" || cmd == "nowplaying" {
				o.Music.Do(CmdMusicNow) // the card follows the text, when the bubble in front of it has ended
			}
		}
		res := chatResult{req: req, reply: reply}
		select {
		case o.replyCh <- res:
		case <-o.ctx.Done():
		}
		return
	}
	if cmd, args, ok := SlashCommand(text); ok && cmd != "cari" && o.tray.Host != nil {
		o.slash(ctx, req, cmd, args) // slash commands never go to the LLM
		return
	}
	reply, err := o.chat.Chat(ctx, text, string(f), history)
	res := chatResult{req: req, reply: reply.Reply, confirmID: reply.ConfirmID, search: reply.Search, sources: SourceNames(reply.Sources)}
	if errors.Is(err, context.Canceled) && o.ctx.Err() == nil {
		return // Esc: already handled on the UI thread
	}
	if err != nil {
		res.fail = agent.ClassifyChatError(err)
		// the token is only ever in a request header, never in err
		o.log.Warn("chat failed", "kind", string(res.fail), "err", err.Error(), "ms", time.Since(start).Milliseconds())
	} else {
		o.log.Info("chat ok", "ms", time.Since(start).Milliseconds())
	}
	select {
	case o.replyCh <- res:
	case <-o.ctx.Done():
	}
}

// answer sends Enter/Esc on a proposal. For Enter the real outcome (saved
// or not) comes back as the reply; Esc was already shown locally.
func (o *Overlay) answer(ctx context.Context, cancel context.CancelFunc, req int, id string, yes bool) {
	defer cancel()
	reply, err := o.chat.Confirm(ctx, id, yes)
	if !yes {
		if err != nil {
			o.log.Warn("cancel proposal failed (it expires on its own)", "err", err.Error())
		}
		return
	}
	if errors.Is(err, context.Canceled) && o.ctx.Err() == nil {
		return
	}
	res := chatResult{req: req, reply: reply}
	if err != nil {
		res.fail = agent.ClassifyChatError(err)
		o.log.Warn("confirm failed", "kind", string(res.fail), "err", err.Error())
	} else {
		o.log.Info("confirm ok")
	}
	select {
	case o.replyCh <- res:
	case <-o.ctx.Done():
	}
}

func (o *Overlay) decline(now time.Time) {
	if id := o.p.Decline(now); id != "" {
		// not tied to Esc: the server should still hear about the cancel
		ctx, cancel := context.WithTimeout(o.ctx, chatTimeout)
		go o.answer(ctx, cancel, 0, id, false)
	}
}

func (o *Overlay) tick(now time.Time) {
	if o.Music != nil {
		o.p.SetMusic(o.Music.Playing() && !o.eco, now) // not in eco mode or with animations off (Dancing checks that)
	}
	wasKeys := o.p.KeysWanted()
	for drained := false; !drained; {
		select {
		case out := <-o.formCh:
			if out.Form != o.p.Form {
				o.formStart = now
			}
			if out.Motion {
				o.motionAt = now
			}
			if o.charHidden {
				out.Speech = "" // hidden: the pose follows, but no unasked bubble
			}
			o.p.OnForm(out, now)
		case r := <-o.replyCh:
			if r.req != o.p.Req() {
				o.log.Debug("stale chat result dropped", "req", r.req)
				continue
			}
			switch {
			case r.fail != "":
				o.p.OnChatFailed(FailText(r.fail), now)
			case r.confirmID != "":
				o.p.OnProposal(r.reply, r.confirmID, now)
			case r.search:
				o.p.OnSearchReply(r.reply, r.sources, now)
			default:
				o.p.OnReply(r.reply, now)
			}
		default:
			drained = true
		}
	}
	o.drainWorklog(now)
	o.drainCalendar(now)
	o.drainTegur(now)
	o.drainChoice(now)
	o.drainChat(now)
	o.drainSay(now)
	o.drainJoke(now)
	o.drainNow(now)
	o.drainMusic(now)
	o.tickMusic(now)
	o.tickJokeImage(now)
	o.tickDrag(now)
	o.tickMove(now)
	o.p.SetHover(o.hover.OnBubble())
	o.drainWater(now)
	o.trayTick()
	o.updateEco(now)
	o.p.Tick(now)
	if o.p.KeysWanted() && !wasKeys { // a proposal, or the text box back after a failure
		pSetForegroundWindow.Call(o.hwnd) //nolint:errcheck
	}
	o.sync(now)
	o.settleWindow(now)
}

// sync applies the presenter state: show/hide, timer rate, and redraw.
func (o *Overlay) sync(now time.Time) {
	want := o.p.Visible() || o.cal != nil || o.mc != nil || o.jokeImg.Active() || o.idleCharacter() || o.keyMove != nil || o.mdrag != nil || o.lcal != nil
	if want != o.shown {
		o.shown = want
		o.visible.Store(o.shown)
		if o.shown {
			o.place()
			cmd := uintptr(swShowNoActive)
			if o.p.Typing() || o.cal != nil || o.mc != nil {
				cmd = swShow
			}
			o.render(now)                                                                          // content first, then show: no flash of stale frame
			pShowWindow.Call(o.hwnd, cmd)                                                          //nolint:errcheck
			pSetWindowPos.Call(o.hwnd, hwndTopmost, 0, 0, 0, 0, swpNoMove|swpNoSize|swpNoActivate) //nolint:errcheck
			pSetTimer.Call(o.hwnd, timerID, o.visibleMs, 0)                                        //nolint:errcheck
		} else {
			pShowWindow.Call(o.hwnd, swHide)               //nolint:errcheck
			pSetTimer.Call(o.hwnd, timerID, hiddenTick, 0) //nolint:errcheck
		}
		return
	}
	if o.shown {
		if o.mc != nil { // the music card draws itself in tickMusic, four times a second at most
			return
		}
		if o.jokeImg.Active() { // a picture does not move: draw it again only now and then (a moving line: up to 20 a second)
			every := stillFrameInterval
			if c := o.jokeImg.Card(); c != nil && c.Moving != nil && c.Moving(now) {
				every = c.Frame
			}
			if now.Sub(o.lastIdleDraw) < every {
				return
			}
			o.lastIdleDraw = now
			o.render(now)
			return
		}
		if o.p.WaitFrameSkipped(now, o.lastIdleDraw, o.lastWait, o.p.NoAnimations || o.eco) {
			return
		}
		if o.p.Circles() {
			o.lastIdleDraw = now
		}
		if o.idleFrameSkipped(now) {
			return
		}
		o.render(now)
	}
}

// monitors returns HMONITORs with the primary first.
func monitors() []uintptr {
	var hs []uintptr
	cb := windows.NewCallback(func(h, _, _, _ uintptr) uintptr { hs = append(hs, h); return 1 })
	pEnumDisplayMonitors.Call(0, 0, cb, 0) //nolint:errcheck
	sort.SliceStable(hs, func(i, j int) bool { return isPrimary(hs[i]) && !isPrimary(hs[j]) })
	return hs
}

func monitorInfoOf(h uintptr) monitorInfo {
	mi := monitorInfo{}
	mi.Size = uint32(unsafe.Sizeof(mi))
	pGetMonitorInfoW.Call(h, uintptr(unsafe.Pointer(&mi))) //nolint:errcheck
	return mi
}

func isPrimary(h uintptr) bool { return monitorInfoOf(h).Flags&monitorPrimary != 0 }

// place picks the configured monitor, its DPI scale and the work area, and
// puts the window (at its current size) where the anchor says.
func (o *Overlay) place() {
	ms := monitors()
	if len(ms) == 0 {
		return
	}
	h := ms[0]
	if o.cfg.Monitor > 0 && o.cfg.Monitor < len(ms) {
		h = ms[o.cfg.Monitor]
	}
	o.loadPos()
	o.usePos = false
	if o.charPos != nil { // the monitor the owner chose, if it is still there (else the default corner)
		names := make([]string, len(ms))
		for i, m := range ms {
			names[i] = monitorName(m)
		}
		if i := FindMonitor(names, o.charPos.Monitor); i >= 0 {
			h, o.usePos = ms[i], true
		}
	}
	o.monName = monitorName(h)
	var dx, dy uint32 = 96, 96
	pGetDpiForMonitor.Call(h, 0, uintptr(unsafe.Pointer(&dx)), uintptr(unsafe.Pointer(&dy))) //nolint:errcheck
	scale := float64(dx) / 96
	if scale <= 0 {
		scale = 1
	}
	if scale != o.scale && o.drag != nil {
		o.cancelDrag(time.Now()) // another DPI or monitor: a drag in progress is void
	}
	if scale != o.scale && o.mdrag != nil {
		o.cancelMove(time.Now())
	}
	w := monitorInfoOf(h).Work
	o.workL, o.workT = w.Left, w.Top
	o.workW = int(float64(w.Right-w.Left) / scale)
	o.workH = int(float64(w.Bottom-w.Top) / scale)
	o.setAnchor()
	if !o.sizeLoaded {
		o.sizeLoaded = true
		o.bsize = DefaultBubble
		if o.LoadBubbleSize != nil {
			if s, ok := ParseBubbleSize(o.LoadBubbleSize()); ok {
				o.bsize = s
			}
		}
	}
	o.bsize = o.limits().Clamp(o.bsize)
	if o.winW == 0 {
		o.winW, o.winH = WindowW, WindowH
	}
	if scale != o.scale || o.canvas == nil || o.face == nil {
		o.scale = scale
		if f, err := NewFace(fontSize * scale); err == nil {
			o.face = f
		}
		o.canvas = nil
	}
	o.applyWindow(o.winW, o.winH)
}

// limits are the bounds of the bubble on this screen and place.
func (o *Overlay) limits() Limits {
	roomW, roomVert := o.anchor.RoomFor(o.workW, o.workH, o.below)
	return LimitsFor(o.workW, o.workH, roomW, roomVert)
}

// applyWindow gives the window the size w x h (logical px): a new canvas when
// the size changed, and the position that keeps the character where it is.
func (o *Overlay) applyWindow(w, h int) {
	if o.canvas == nil || w != o.winW || h != o.winH {
		o.winW, o.winH = w, h
		o.canvas = NewCanvas(int(float64(w)*o.scale), int(float64(h)*o.scale))
		o.freeDIB()
		o.sceneText = "\x00" // force relayout
	}
	x, y, charIn := o.anchor.Place(o.workW, o.workH, o.winW, o.winH, o.below)
	x, y = max(x, 0), max(y, 0)
	if charIn != o.charIn {
		o.charIn = charIn
		o.sceneText = "\x00" // the character moved in the window: lay out again
	}
	o.pos = point32{o.workL + int32(float64(x)*o.scale), o.workT + int32(float64(y)*o.scale)}
}

// curSize is the bubble size to lay out with: the dragged one while dragging.
func (o *Overlay) curSize() BubbleSize {
	if o.drag != nil {
		return o.drag.Cur
	}
	return o.bsize
}

// exactWidth: a bubble of a size the owner chose has exactly that width; the
// default size shrinks to its text, as before.
func (o *Overlay) exactWidth() bool {
	return (o.drag != nil && o.drag.Moved) || !o.bsize.IsDefault()
}

// fitWindow sizes the window for what is shown now (bubble, picture card,
// calendar) and lets it fall back to the basic size 3 s after the last one closed.
func (o *Overlay) fitWindow(now time.Time, txt string, compact bool) {
	needW, needH, up := 0, 0, false
	switch {
	case o.cal != nil:
		o.plan.Reset() // the calendar card is made for the basic window
	case o.mc != nil:
		needW, needH = MusicNeed()
		up = true
	case o.jokeImg.Active():
		needW, needH = o.jokeImg.Card().Need()
		up = true
	case compact: // only the circles: its own small size, not the one the owner chose
		needW, needH = CompactNeed(txt, o.measure)
		up = true
	case txt != "":
		needW, needH = BubbleNeed(txt, o.curSize(), o.exactWidth(), o.measure)
		up = true
	}
	below := false
	if needH > CharH && o.cal == nil && o.mc == nil && !o.jokeImg.Active() { // the room the bubble needs decides if it goes below the character
		below = o.anchor.Below(o.workW, o.workH, needH-CharH)
	}
	maxW, maxH := o.anchor.MaxWindow(o.workW, o.workH)
	w, h := o.plan.Plan(now, needW, needH, up, maxW, maxH)
	if w != o.winW || h != o.winH || below != o.below {
		o.below = below
		o.applyWindow(w, h)
	}
}

func (o *Overlay) render(now time.Time) {
	if o.canvas == nil || o.face == nil {
		o.place()
		if o.canvas == nil || o.face == nil {
			return
		}
	}
	txt, compact := o.p.WaitLayout()
	o.fitWindow(now, txt, compact)
	if o.mc != nil { // the music card replaces the character and the bubble, as the calendar does
		o.drawMusic(now)
		return
	}
	if o.jokeImg.Active() { // a joke picture replaces the character and the bubble
		if c := o.jokeImg.Card(); c.Scale != o.scale { // the screen changed under it: drop it
			o.jokeImg.Close()
		} else {
			if c.Update != nil { // the now-playing card moves its line
				c.Update(now)
			}
			DrawImageCard(o.canvas, c, o.scale)
			o.present()
			return
		}
	}
	if o.cal != nil { // the calendar card replaces the character and the bubble
		DrawCalendar(o.canvas, o.cal, o.face, o.measure, o.scale)
		o.present()
		return
	}
	key := txt
	if compact {
		key = "" + txt
	}
	if key != o.sceneText {
		lay := Layout{WinW: o.winW, WinH: o.winH, Char: o.charIn, Right: o.anchor.Right(), Below: o.below}
		if compact {
			o.scene = ComputeSceneCompact(lay, txt, o.measure)
		} else {
			o.scene = ComputeSceneLaid(lay, o.curSize(), o.exactWidth(), txt, o.measure)
		}
		o.sceneText = key
	}
	motion := 0.0
	if d := now.Sub(o.motionAt).Seconds(); d < 1 {
		motion = 1 - d
	}
	lines := WithDots(o.scene.All, o.p.TextDots(now))
	n := o.p.Revealed(now)
	lines = RevealLines(lines, n)
	sc := o.scene.View(lines, o.p.ScrollUp(len(lines)-o.scene.RowCount()))
	if !compact && o.p.Circles() {
		sc = sc.WithCirclesRow()
	}
	if sc.Dots.On {
		sc.Dots.Still, sc.Dots.T = o.p.NoAnimations || o.eco, o.p.WaitingFor(now)
	}
	o.lastWait = o.p.State
	sc.GripHot = o.drag != nil || o.hover.Hit == HitGrip
	if n == 0 {
		sc.Bubble.W = 0 // hop first, then the answer is typed out
	}
	look := o.p.Look(now)
	a := Anim{T: look.T, Motion: motion, Phase: look.Phase, Hop: look.Hop, Still: o.p.NoAnimations || o.eco,
		Talk: look.Talk, Nod: look.Nod, Env: look.Env, Stage: o.p.Stage, Water: look.Water, Bounce: look.Bounce}
	if o.FocusProgress != nil {
		if frac, ok := o.FocusProgress(now); ok {
			a.Progress = frac
		}
	}
	if look.Form == o.p.Form {
		a.T = now.Sub(o.formStart).Seconds()
	}
	Frame(o.canvas, o.renderer, sc, look.Form, o.face, a, o.scale)
	o.present()
}

func (o *Overlay) ensureDIB(w, h int) bool {
	if o.memDC != 0 && len(o.bits) == w*h*4 {
		return true
	}
	o.freeDIB()
	screen, _, _ := pGetDC.Call(0)
	defer pReleaseDC.Call(0, screen) //nolint:errcheck
	o.memDC, _, _ = pCreateCompatibleDC.Call(screen)
	bi := bitmapInfoHeader{Width: int32(w), Height: -int32(h), Planes: 1, BitCount: 32}
	bi.Size = uint32(unsafe.Sizeof(bi))
	var bits unsafe.Pointer
	o.dib, _, _ = pCreateDIBSection.Call(o.memDC, uintptr(unsafe.Pointer(&bi)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if o.dib == 0 || bits == nil {
		o.log.Error("CreateDIBSection failed")
		o.freeDIB()
		return false
	}
	pSelectObject.Call(o.memDC, o.dib) //nolint:errcheck
	o.bits = unsafe.Slice((*byte)(bits), w*h*4)
	return true
}

func (o *Overlay) freeDIB() {
	if o.dib != 0 {
		pDeleteObject.Call(o.dib) //nolint:errcheck
		o.dib = 0
	}
	if o.memDC != 0 {
		pDeleteDC.Call(o.memDC) //nolint:errcheck
		o.memDC = 0
	}
	o.bits = nil
}

// present copies the canvas (premultiplied RGBA) into the DIB (premultiplied
// BGRA) and updates the layered window.
func (o *Overlay) present() {
	img := o.canvas.Img
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if !o.ensureDIB(w, h) {
		return
	}
	src, dst := img.Pix, o.bits
	for i := 0; i+3 < len(src); i += 4 {
		dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], src[i+3]
	}
	screen, _, _ := pGetDC.Call(0)
	defer pReleaseDC.Call(0, screen) //nolint:errcheck
	sz := size32{int32(w), int32(h)}
	var origin point32
	blend := [4]byte{0, 0, 255, acSrcAlpha} // AC_SRC_OVER, 0, alpha 255, AC_SRC_ALPHA
	pUpdateLayeredWindow.Call(o.hwnd, screen, uintptr(unsafe.Pointer(&o.pos)), uintptr(unsafe.Pointer(&sz)),
		o.memDC, uintptr(unsafe.Pointer(&origin)), 0, uintptr(unsafe.Pointer(&blend)), ulwAlpha) //nolint:errcheck
}
