package overlay

import (
	"testing"
	"time"
)

var hp0 = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)

func sec(n float64) time.Duration { return time.Duration(n * float64(time.Second)) }

func TestHoverPauseFreezesAndLeavesAtLeastThreeSeconds(t *testing.T) {
	h := NewHoverPause(hp0.Add(10 * time.Second))
	if h.Tick(hp0.Add(9*time.Second), false) {
		t.Fatal("expired before the time")
	}
	// the cursor arrives with 4 s left and stays 30 s: nothing expires
	if h.Tick(hp0.Add(6*time.Second), true) || !h.Paused() {
		t.Fatal("not paused")
	}
	for s := 7; s <= 36; s++ {
		if h.Tick(hp0.Add(time.Duration(s)*time.Second), true) {
			t.Fatalf("expired while the cursor was on it (%d s)", s)
		}
	}
	// it leaves: the 4 s that were left are back
	if h.Tick(hp0.Add(36*time.Second), false) || h.Paused() {
		t.Fatal("still paused after the cursor left")
	}
	if h.Tick(hp0.Add(36*time.Second+3900*time.Millisecond), false) {
		t.Fatal("expired before the rest of 4 s")
	}
	if !h.Tick(hp0.Add(40*time.Second), false) {
		t.Fatal("not expired after the rest")
	}
}

func TestHoverPauseLeavesNoLessThanThreeSecondsAtTheLastMoment(t *testing.T) {
	h := NewHoverPause(hp0.Add(10 * time.Second))
	h.Tick(hp0.Add(9900*time.Millisecond), true) // 0.1 s left
	h.Tick(hp0.Add(20*time.Second), true)
	h.Tick(hp0.Add(20*time.Second), false) // leaves
	if h.Tick(hp0.Add(22900*time.Millisecond), false) {
		t.Fatal("closed with less than 3 s left")
	}
	if !h.Tick(hp0.Add(23*time.Second), false) {
		t.Fatal("did not close after 3 s")
	}
	// the cursor arrives after the time was up in the same tick: the picture is saved from closing
	h = NewHoverPause(hp0.Add(10 * time.Second))
	if h.Tick(hp0.Add(10*time.Second), true) {
		t.Fatal("closed at the moment the cursor came")
	}
}

func TestHoverPauseIsAtMostSixtySecondsInAll(t *testing.T) {
	h := NewHoverPause(hp0.Add(5 * time.Second))
	h.Tick(hp0.Add(time.Second), true) // 4 s left
	// the cursor stays: at 61 s the 60 s are used, the time runs again with 4 s left
	for s := 2; s < 61; s++ {
		if h.Tick(hp0.Add(time.Duration(s)*time.Second), true) {
			t.Fatalf("expired at %d s", s)
		}
	}
	if h.Tick(hp0.Add(61*time.Second), true) {
		t.Fatal("expired at the moment the pause ended")
	}
	if h.Paused() {
		t.Fatal("still paused after 60 s")
	}
	if h.Tick(hp0.Add(64900*time.Millisecond), true) {
		t.Fatal("expired before the 4 s")
	}
	if !h.Tick(hp0.Add(65*time.Second), true) {
		t.Fatal("a cursor left on it kept it up for ever")
	}
	// the total is for all pauses together: 40 s + 40 s gives only 60 s
	h = NewHoverPause(hp0.Add(5 * time.Second))
	h.Tick(hp0.Add(time.Second), true)
	h.Tick(hp0.Add(41*time.Second), false) // 40 s held, deadline 45 s
	if h.Tick(hp0.Add(42*time.Second), true) {
		t.Fatal("expired when the cursor came back")
	}
	for s := 43; s <= 62; s++ {
		h.Tick(hp0.Add(time.Duration(s)*time.Second), true)
	}
	if h.Paused() { // 40 + 20 = 60 s used
		t.Fatal("the second pause went over the total")
	}
	h.Tick(hp0.Add(62*time.Second), true)
	if h.Tick(hp0.Add(62*time.Second), true) {
		t.Fatal("expired")
	}
	if !h.Tick(hp0.Add(70*time.Second), true) {
		t.Fatal("did not expire after the total was used")
	}
}

func TestJokeBubbleStopsWhileTheCursorIsOnIt(t *testing.T) {
	p := &Presenter{}
	p.SayJoke("Satu candaan", 8*time.Second, hp0)
	if p.State != Showing {
		t.Fatalf("state %v", p.State)
	}
	p.SetHover(true)
	for s := 1; s <= 30; s++ { // 30 s on the bubble
		p.Tick(hp0.Add(time.Duration(s) * time.Second))
		if p.State != Showing {
			t.Fatalf("the bubble closed under the cursor at %d s", s)
		}
	}
	p.SetHover(false)
	p.Tick(hp0.Add(31 * time.Second)) // left: 3 s at least (it had been up 1 s of 8 when the cursor came)
	p.Tick(hp0.Add(33 * time.Second))
	if p.State != Showing {
		t.Fatal("closed before the rest")
	}
	p.Tick(hp0.Add(40 * time.Second))
	if p.State != Idle {
		t.Fatalf("not closed after the rest: %v", p.State)
	}
}

func TestOtherBubblesIgnoreTheCursor(t *testing.T) {
	p := &Presenter{}
	p.Say("Halo", 8*time.Second, hp0)
	p.SetHover(true)
	p.Tick(hp0.Add(9 * time.Second))
	if p.State != Idle {
		t.Fatal("an ordinary bubble waited for the cursor")
	}
}

func TestJokePictureStopsWhileTheCursorIsOnIt(t *testing.T) {
	data := testPNG(100, 80)
	j := &JokeImage{Free: func() {}}
	if !j.Offer(data, 1, hp0, false, 300, 7*time.Second) { // the speed "cepat"
		t.Fatal("not taken")
	}
	if !j.card.Until.Equal(hp0.Add(7 * time.Second)) {
		t.Fatalf("until %v", j.card.Until)
	}
	if j.Tick(hp0.Add(6*time.Second), false, true) || j.Tick(hp0.Add(60*time.Second), false, true) || !j.Active() {
		t.Fatal("the picture closed under the cursor")
	}
	if j.Tick(hp0.Add(61*time.Second), false, false) { // the cursor left; 1 s was left, so 3 s now
		t.Fatal("closed at once")
	}
	if !j.Tick(hp0.Add(64*time.Second), false, false) || j.Active() {
		t.Fatal("did not close after the rest")
	}
	// Esc closes it at once, also under the cursor
	j.Offer(data, 1, hp0, false, 300, 18*time.Second) // "lama"
	j.Tick(hp0.Add(time.Second), false, true)
	if !j.Tick(hp0.Add(2*time.Second), true, true) || j.Active() {
		t.Fatal("Esc did not close the picture under the cursor")
	}
	// 0 is the default time
	j.Offer(data, 1, hp0, false, 300, 0)
	if !j.card.Until.Equal(hp0.Add(ImageShowFor)) {
		t.Fatalf("default time %v", j.card.Until)
	}
}
