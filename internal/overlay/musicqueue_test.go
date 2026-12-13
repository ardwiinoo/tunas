package overlay

import (
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/music"
)

// ---- the recogniser of the drag ----

func TestSwipeThresholdsDirectionAndClick(t *testing.T) {
	w := 290.0
	for _, tc := range []struct {
		name   string
		dx, dy float64
		remove bool
		click  bool
	}{
		{"far to the left", -90, 2, true, false},
		{"a quarter of the width, under 80 px", -75, 0, true, false},
		{"just under both limits", -70, 0, false, false},
		{"to the right", 120, 0, false, false},
		{"vertical", -10, -90, false, false},
		{"vertical with a left drift", -60, 70, false, false},
		{"under the slop: a click", -3, 2, false, true},
	} {
		var s Swipe
		s.Begin(1, 200, 50, w)
		s.Move(200+tc.dx, 50+tc.dy)
		remove, click := s.End(200+tc.dx, 50+tc.dy)
		if remove != tc.remove || click != tc.click {
			t.Errorf("%s: remove %v click %v", tc.name, remove, click)
		}
		if s.Active() {
			t.Errorf("%s: still active after the release", tc.name)
		}
	}
}

func TestSwipeFollowsOnlyToTheLeftAndEscCancels(t *testing.T) {
	var s Swipe
	s.Begin(0, 100, 10, 290)
	if off := s.Move(60, 11); off != -40 {
		t.Fatalf("offset %v", off)
	}
	if off := s.Move(150, 11); off != 0 {
		t.Fatalf("a drag to the right moved the row: %v", off)
	}
	s.Move(10, 11)
	s.Cancel()
	if remove, _ := s.End(0, 10); remove || s.Active() {
		t.Fatal("a cancelled drag removed the row")
	}
	// a vertical drag decides early and never turns into a removal, even if it goes far to the left later
	s.Begin(0, 100, 10, 290)
	s.Move(100, 40)
	s.Move(-200, 40)
	if remove, _ := s.End(-200, 40); remove {
		t.Fatal("vertical drag removed the row")
	}
}

func TestSwipeAllocatesNothing(t *testing.T) {
	var s Swipe
	if a := testing.AllocsPerRun(200, func() {
		s.Begin(1, 100, 10, 290)
		for x := 100.0; x > 0; x -= 7 {
			s.Move(x, 12)
		}
		s.End(0, 12)
	}); a != 0 {
		t.Fatalf("%v allocations", a)
	}
}

// ---- the card ----

func queueCard(rows []MusicRow) (*MusicCard, *time.Time) {
	c := NewMusicCard()
	now := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	c.q.Clock = func() time.Time { return now }
	c.Update(MusicSnap{Conn: music.ConnLine(music.Status{State: music.Memutar}), Volume: 50, Queue: rows})
	return c, &now
}

func qrows() []MusicRow {
	return []MusicRow{{Title: "A", URI: "a"}, {Title: "B", URI: "b"}, {Title: "C", URI: "c", Locked: true}, {Title: "D", URI: "d", FromSpotify: true}}
}

func TestDraggingARowToTheLeftRemovesItOnRelease(t *testing.T) {
	for _, s := range muScales {
		c, _ := queueCard(qrows())
		l := c.Layout()
		x, y := centre(l.QueueRows[1])
		if r := c.Click(x, y); r.Kind != MuNone {
			t.Fatal("the press acted")
		}
		if !c.Dragging() {
			t.Fatal("no drag started")
		}
		c.Drag(x-100, y)
		if row, dx := c.SwipeOffset(); row != 1 || dx != -100 {
			t.Fatalf("scale %v: row %d dx %v", s, row, dx)
		}
		if r := c.ClickUp(x-100, y); r.Kind != MuRemove || r.Pct != 1 {
			t.Fatalf("release: %+v", r)
		}
		// a short drag removes nothing
		c.Click(x, y)
		c.Drag(x-30, y)
		if r := c.ClickUp(x-30, y); r.Kind != MuNone {
			t.Fatalf("short drag: %+v", r)
		}
		// Esc in the middle of a drag cancels it and does not close the card
		c.Click(x, y)
		c.Drag(x-120, y)
		if r := c.Key(MuEsc); r.Kind != MuNone {
			t.Fatalf("Esc closed the card during a drag: %+v", r)
		}
		if r := c.ClickUp(x-120, y); r.Kind != MuNone {
			t.Fatalf("a cancelled drag removed: %+v", r)
		}
	}
}

func TestLockedAndSpotifyRowsDoNotSwipeAndShake(t *testing.T) {
	for _, i := range []int{2, 3} {
		c, now := queueCard(qrows())
		l := c.Layout()
		x, y := centre(l.QueueRows[i])
		c.Click(x, y)
		if c.Dragging() {
			t.Fatalf("row %d began a drag", i)
		}
		if c.ShakeOffset(i) == 0 {
			t.Fatal("the row did not shake")
		}
		if c.Msg == "" {
			t.Fatal("no sentence for the owner")
		}
		if r := c.ClickUp(x-150, y); r.Kind != MuNone {
			t.Fatalf("removed: %+v", r)
		}
		*now = now.Add(300 * time.Millisecond)
		if c.ShakeOffset(i) != 0 {
			t.Fatal("the shake did not end")
		}
		// the Delete key on it explains instead of removing
		c.q.sel = i + 1
		if r := c.Key(MuDelete); r.Kind != MuNone {
			t.Fatalf("Delete removed a locked row: %+v", r)
		}
	}
}

func TestTheCrossAndTheDeleteKeyRemoveTheRow(t *testing.T) {
	c, _ := queueCard(qrows())
	l := c.Layout()
	x, y := centre(l.QueueDel(0))
	c.Click(x, y)
	if r := c.ClickUp(x, y); r.Kind != MuRemove || r.Pct != 0 {
		t.Fatalf("cross: %+v", r)
	}
	// the cross of a locked row is no button
	x, y = centre(l.QueueDel(2))
	c.Click(x, y)
	if r := c.ClickUp(x, y); r.Kind != MuNone {
		t.Fatalf("locked cross: %+v", r)
	}
	// the Delete key removes the row under the pointer or the marked one, but not while typing
	c.Hover(centre(l.QueueRows[1]))
	if r := c.Key(MuDelete); r.Kind != MuRemove || r.Pct != 1 {
		t.Fatalf("Delete: %+v", r)
	}
	c.Draft = "kopi"
	c.Focus = MuFocusSearch
	if r := c.Key(MuDelete); r.Kind != MuNone {
		t.Fatalf("Delete while typing: %+v", r)
	}
}

func TestClearNeedsTwoClicksWithinThreeSeconds(t *testing.T) {
	c, now := queueCard(qrows())
	x, y := centre(c.Layout().ClearBtn())
	c.Click(x, y)
	if r := c.ClickUp(x, y); r.Kind != MuNone || !c.ClearAsking() {
		t.Fatalf("first click: %+v asking %v", r, c.ClearAsking())
	}
	*now = now.Add(2 * time.Second)
	c.Click(x, y)
	if r := c.ClickUp(x, y); r.Kind != MuClear {
		t.Fatalf("second click: %+v", r)
	}
	if c.ClearAsking() {
		t.Fatal("still asking after the answer")
	}
	// too late: it asks again
	c.Click(x, y)
	c.ClickUp(x, y)
	*now = now.Add(4 * time.Second)
	if c.ClearAsking() {
		t.Fatal("the question did not end after 3 s")
	}
	c.Click(x, y)
	if r := c.ClickUp(x, y); r.Kind != MuNone {
		t.Fatalf("a late second click removed everything: %+v", r)
	}
	// no button when nothing can be removed
	locked, _ := queueCard([]MusicRow{{Title: "C", Locked: true}})
	lx, ly := centre(locked.Layout().ClearBtn())
	locked.Click(lx, ly)
	if r := locked.ClickUp(lx, ly); r.Kind != MuNone {
		t.Fatalf("clear with only locked songs: %+v", r)
	}
}

func TestUndoBarShowsForFiveSecondsAndItsButtonUndoes(t *testing.T) {
	c, now := queueCard(qrows())
	if c.UndoShowing() {
		t.Fatal("undo before any removal")
	}
	c.ShowUndo()
	*now = now.Add(4900 * time.Millisecond)
	x, y := centre(c.Layout().UndoBtn())
	c.Click(x, y)
	if r := c.ClickUp(x, y); r.Kind != MuUndo {
		t.Fatalf("undo: %+v", r)
	}
	*now = now.Add(200 * time.Millisecond)
	if c.UndoShowing() {
		t.Fatal("undo still up after 5 s")
	}
}

func TestQueueRowsAreKeyboardReachable(t *testing.T) {
	c, _ := queueCard(qrows())
	c.Key(MuTab)
	if c.Focus != MuFocusQueue || c.SelRow() != 0 {
		t.Fatalf("focus %v row %d", c.Focus, c.SelRow())
	}
	c.Key(MuDown)
	c.Key(MuDown)
	if c.SelRow() != 2 {
		t.Fatalf("row %d", c.SelRow())
	}
	c.Key(MuUp)
	if r := c.Key(MuDelete); r.Kind != MuRemove || r.Pct != 1 {
		t.Fatalf("%+v", r)
	}
	c.Key(MuTab)
	if c.Focus != MuFocusSearch {
		t.Fatal("Tab did not leave the queue")
	}
}

func TestRemoveRequestsAreNotGatedButClearAndUndoAre(t *testing.T) {
	var g ActionGate
	now := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	rm := MuReq{Kind: MuRemove, Pct: 0}
	if !g.Allow(rm, now) || !g.Allow(rm, now.Add(time.Millisecond)) {
		t.Fatal("two removals of the first row in a row (the list moved up) were blocked")
	}
	if !g.Allow(MuReq{Kind: MuClear}, now) || g.Allow(MuReq{Kind: MuClear}, now.Add(time.Millisecond)) {
		t.Fatal("clear")
	}
}
