package bot

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	tg "github.com/go-telegram/bot"
)

type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	timers  []*fakeTimer
	edits   []string
	editErr error
}

type fakeTimer struct {
	at      time.Time
	f       func()
	stopped bool
}

func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }

func (c *fakeClock) After(d time.Duration, f func()) (stop func()) {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTimer{at: c.now.Add(d), f: f}
	c.timers = append(c.timers, t)
	return func() { t.stopped = true }
}

// advance moves the clock and runs the timers that are due, in order.
func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var due []*fakeTimer
	rest := c.timers[:0]
	for _, t := range c.timers {
		if !t.stopped && !t.at.After(c.now) {
			due = append(due, t)
		} else if !t.stopped {
			rest = append(rest, t)
		}
	}
	c.timers = rest
	c.mu.Unlock()
	for _, t := range due {
		t.f()
	}
}

func newEditor() (*Editor, *fakeClock) {
	c := &fakeClock{now: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}
	e := &Editor{Now: c.Now, AfterFunc: c.After, Edit: func(_ context.Context, chat int64, msg int, r Reply) error {
		c.mu.Lock()
		c.edits = append(c.edits, r.Text)
		c.mu.Unlock()
		return nil
	}}
	return e, c
}

func (c *fakeClock) got() string { c.mu.Lock(); defer c.mu.Unlock(); return strings.Join(c.edits, "|") }

func TestEditorEditsAtOnceWhenNotThrottled(t *testing.T) {
	e, c := newEditor()
	ctx := context.Background()
	e.Apply(ctx, 1, 10, Reply{Text: "a"})
	e.Apply(ctx, 1, 10, Reply{Text: "b"})
	if c.got() != "a|b" || e.Version(1, 10) != 2 {
		t.Fatalf("edits %q version %d", c.got(), e.Version(1, 10))
	}
}

func TestEditorThrottlesToOneEditASecondAndShowsTheLastState(t *testing.T) {
	e, c := newEditor()
	ctx := context.Background()
	e.Apply(ctx, 1, 10, Reply{Text: "1", Throttle: true}) // the first goes at once
	if c.got() != "1" {
		t.Fatalf("first: %q", c.got())
	}
	c.advance(100 * time.Millisecond)
	e.Apply(ctx, 1, 10, Reply{Text: "2", Throttle: true})
	c.advance(100 * time.Millisecond)
	e.Apply(ctx, 1, 10, Reply{Text: "3", Throttle: true})
	c.advance(100 * time.Millisecond)
	e.Apply(ctx, 1, 10, Reply{Text: "4", Throttle: true})
	if c.got() != "1" {
		t.Fatalf("edited within a second: %q", c.got())
	}
	c.advance(699 * time.Millisecond) // 0.999 s after the first
	if c.got() != "1" {
		t.Fatalf("edited before the second was over: %q", c.got())
	}
	c.advance(time.Millisecond)
	if c.got() != "1|4" { // 2 and 3 were merged away
		t.Fatalf("after the wait: %q", c.got())
	}
	// after a quiet second the next one goes at once again
	c.advance(1100 * time.Millisecond)
	e.Apply(ctx, 1, 10, Reply{Text: "5", Throttle: true})
	if c.got() != "1|4|5" {
		t.Fatalf("after a quiet second: %q", c.got())
	}
	// another message has its own clock
	e.Apply(ctx, 1, 11, Reply{Text: "x", Throttle: true})
	e.Apply(ctx, 1, 11, Reply{Text: "y", Throttle: true})
	if c.got() != "1|4|5|x" {
		t.Fatalf("two messages: %q", c.got())
	}
	// a reply that is not throttled is never held back
	e.Apply(ctx, 1, 10, Reply{Text: "final"})
	if !strings.HasSuffix(c.got(), "|final") {
		t.Fatalf("not throttled: %q", c.got())
	}
}

func TestEditorExpiryRemovesTheButtonsUnlessTheMessageChanged(t *testing.T) {
	e, c := newEditor()
	ctx := context.Background()
	e.Apply(ctx, 1, 10, Reply{Text: "diset", Expire: &Expire{After: 10 * time.Second, Text: "diset (tanpa tombol)"}})
	c.advance(9*time.Second + 900*time.Millisecond)
	if c.got() != "diset" {
		t.Fatalf("expired early: %q", c.got())
	}
	c.advance(100 * time.Millisecond)
	if c.got() != "diset|diset (tanpa tombol)" {
		t.Fatalf("expiry: %q", c.got())
	}
	// the message was edited before the expiry (a tap on Batal): the old plan is dropped
	e.Apply(ctx, 1, 20, Reply{Text: "diset", Expire: &Expire{After: 10 * time.Second, Text: "tanpa tombol"}})
	c.advance(4 * time.Second)
	e.Apply(ctx, 1, 20, Reply{Text: "dibatalkan"})
	c.advance(10 * time.Second)
	if strings.Contains(c.got(), "tanpa tombol|") || strings.HasSuffix(c.got(), "tanpa tombol") && !strings.Contains(c.got(), "diset (tanpa tombol)") {
		t.Fatalf("the expiry overwrote a newer message: %q", c.got())
	}
	if got := c.got(); !strings.HasSuffix(got, "dibatalkan") {
		t.Fatalf("the last edit is not the cancel: %q", got)
	}
}

func TestEditorKeepsToAFixedNumberOfMessages(t *testing.T) {
	e, _ := newEditor()
	for i := 0; i < 1000; i++ {
		e.Apply(context.Background(), 1, i, Reply{Text: "x"})
	}
	e.mu.Lock()
	n := len(e.msgs)
	e.mu.Unlock()
	if n > 2*editorKeep {
		t.Fatalf("%d messages remembered", n)
	}
}

// ---- the menu of commands ----

type fakeMenu struct {
	calls int
	got   []string
	err   error
}

func (f *fakeMenu) SetMyCommands(_ context.Context, p *tg.SetMyCommandsParams) (bool, error) {
	f.calls++
	for _, c := range p.Commands {
		f.got = append(f.got, c.Command)
	}
	return f.err == nil, f.err
}

func TestTheMenuIsValidAndMatchesTheCommands(t *testing.T) {
	if err := ValidMenu(MenuCommands); err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile(`(?m)^/([a-z0-9_]+)`)
	inHelp := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(helpText, -1) {
		inHelp[m[1]] = true
	}
	for _, c := range MenuCommands {
		if !inHelp[c.Name] && c.Name != "help" {
			t.Errorf("/%s is in the menu but not in the help text", c.Name)
		}
		for _, secret := range []string{"token", "password", "kunci"} {
			if strings.Contains(strings.ToLower(c.Desc), secret) {
				t.Errorf("the description of /%s mentions %q", c.Name, secret)
			}
		}
	}
	// the new commands of Fase 17a and the picker's are listed
	for _, want := range []string{"solusi", "kb", "remind", "fokus", "dnd", "lembur", "jokes", "cari"} {
		found := false
		for _, c := range MenuCommands {
			found = found || c.Name == want
		}
		if !found {
			t.Errorf("/%s is not in the menu", want)
		}
	}
}

func TestRegisterMenuCallsTelegramOnceWithTheList(t *testing.T) {
	f := &fakeMenu{}
	if err := registerMenu(context.Background(), f, MenuCommands); err != nil {
		t.Fatal(err)
	}
	if f.calls != 1 || len(f.got) != len(MenuCommands) || f.got[0] != MenuCommands[0].Name {
		t.Fatalf("calls %d, sent %v", f.calls, f.got)
	}
}

func TestMenuRulesAreChecked(t *testing.T) {
	bad := [][]MenuCommand{
		nil,
		{{"Bad", "x desc"}},
		{{"has space", "desc ok"}},
		{{"", "desc ok"}},
		{{strings.Repeat("a", 33), "desc ok"}},
		{{"ok", "ab"}},
		{{"ok", strings.Repeat("x", 257)}},
		{{"ok", "desc"}, {"ok", "again"}},
	}
	for i, b := range bad {
		if ValidMenu(b) == nil {
			t.Errorf("case %d accepted", i)
		}
		if f := (&fakeMenu{}); registerMenu(context.Background(), f, b) == nil || f.calls != 0 {
			t.Errorf("case %d reached Telegram", i)
		}
	}
	if err := ValidMenu([]MenuCommand{{"a_1", "tiga"}}); err != nil {
		t.Errorf("a good menu: %v", err)
	}
}
