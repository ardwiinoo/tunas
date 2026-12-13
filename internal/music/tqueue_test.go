package music

import (
	"testing"
	"time"
)

func tr(n string) Track { return Track{Title: n, URI: "spotify:track:" + n} }

var tq0 = time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)

func titles(q *TunasQueue) string {
	s := ""
	for _, it := range q.Items() {
		s += it.Title
	}
	return s
}

func TestQueueAddRemoveClearAndDuplicates(t *testing.T) {
	var q TunasQueue
	for _, n := range []string{"a", "b", "a", "c"} { // a duplicate is allowed
		if err := q.Add(tr(n)); err != nil {
			t.Fatal(err)
		}
	}
	if titles(&q) != "abac" {
		t.Fatal(titles(&q))
	}
	if _, err := q.Remove(9, tq0); err != ErrOutOfRange {
		t.Fatalf("out of range: %v", err)
	}
	if _, err := q.Remove(-1, tq0); err != ErrOutOfRange {
		t.Fatal("negative")
	}
	if _, err := q.Remove(1, tq0); err != nil || titles(&q) != "aac" {
		t.Fatalf("%v %s", err, titles(&q))
	}
	if n := q.Clear(); n != 3 || q.Len() != 0 {
		t.Fatalf("clear %d", n)
	}
}

func TestQueueHoldsAtMostOneHundred(t *testing.T) {
	var q TunasQueue
	for i := 0; i < MaxTunasQueue; i++ {
		if err := q.Add(tr("x")); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.Add(tr("y")); err != ErrQueueFull {
		t.Fatalf("%v", err)
	}
}

func TestUndoWithinFiveSecondsPutsTheSongBackInPlace(t *testing.T) {
	var q TunasQueue
	for _, n := range []string{"a", "b", "c"} {
		q.Add(tr(n))
	}
	q.Remove(1, tq0)
	if q.UndoLeft(tq0.Add(time.Second)) != 4*time.Second {
		t.Fatalf("left %v", q.UndoLeft(tq0.Add(time.Second)))
	}
	if err := q.Undo(tq0.Add(4900 * time.Millisecond)); err != nil || titles(&q) != "abc" {
		t.Fatalf("%v %s", err, titles(&q))
	}
	if err := q.Undo(tq0.Add(time.Second)); err != ErrNothingBack {
		t.Fatal("a second undo")
	}
	q.Remove(0, tq0)
	if err := q.Undo(tq0.Add(5001 * time.Millisecond)); err != ErrNothingBack || titles(&q) != "bc" {
		t.Fatalf("after 5 s: %v %s", err, titles(&q))
	}
	if q.UndoLeft(tq0.Add(10*time.Second)) != 0 {
		t.Fatal("undo left after it ended")
	}
	// undo of a song at the end when the queue got shorter meanwhile
	q.Remove(1, tq0)
	q.Remove(0, tq0.Add(time.Second)) // the newest removal is the one that can be undone
	if err := q.Undo(tq0.Add(2 * time.Second)); err != nil || titles(&q) != "b" {
		t.Fatalf("%v %s", err, titles(&q))
	}
}

func TestHandedSongIsLockedAndSkippedByClear(t *testing.T) {
	var q TunasQueue
	q.Add(tr("a"))
	q.Add(tr("b"))
	it, i, ok := q.NextToHand()
	if !ok || i != 0 || it.Title != "a" {
		t.Fatal("next to hand")
	}
	q.MarkHanded(0)
	if _, err := q.Remove(0, tq0); err != ErrHandedOff || q.Len() != 2 {
		t.Fatalf("remove handed: %v", err)
	}
	if n := q.Clear(); n != 1 || titles(&q) != "a" {
		t.Fatalf("clear kept %s (%d removed)", titles(&q), n)
	}
	if _, _, ok := q.NextToHand(); ok {
		t.Fatal("a handed song is not next to hand again")
	}
	if !q.Played("spotify:track:a") || q.Len() != 0 {
		t.Fatal("the song that plays leaves the queue")
	}
	if q.Played("spotify:track:a") {
		t.Fatal("played twice")
	}
}

func TestHandoffOnlyInTheLastSecondsAndNotWhenPausedOrTaken(t *testing.T) {
	h := 12 * time.Second
	for _, tc := range []struct {
		rem     time.Duration
		playing bool
		want    bool
	}{{60 * time.Second, true, false}, {13 * time.Second, true, false}, {12 * time.Second, true, true}, {3 * time.Second, true, true},
		{0, true, false}, {5 * time.Second, false, false}} {
		if got := HandoffDue(tc.rem, h, tc.playing); got != tc.want {
			t.Errorf("remaining %v playing %v: %v", tc.rem, tc.playing, got)
		}
	}
	if HandoffDue(5*time.Second, 0, true) {
		t.Error("a zero window hands nothing")
	}
}
