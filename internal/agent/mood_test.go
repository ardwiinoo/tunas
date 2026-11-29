package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/ardwiinoo/tunas/internal/forms"
)

// formAt asks the form machine what it shows at now with the agent's mood.
func formAt(a *Agent, now time.Time, idle time.Duration) forms.Form {
	m := forms.New(FormsConfig(testCfg().Forms), nil)
	s := forms.Signals{Now: now, Idle: idle}
	s.SemangatAt, s.KagetAt, s.CoffeeAt = a.moodTimes()
	return m.Step(s).Form
}

func TestFinishedFocusCheersThenTakesACoffeeBreak(t *testing.T) {
	r := newFocusRig(t)
	if _, err := r.a.StartFocus(context.Background(), 25, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	r.tick(25*time.Minute + 20*time.Second)
	if len(r.ends) != 1 || !r.ends[0].Completed {
		t.Fatalf("ends = %+v", r.ends)
	}
	base, _, _ := r.a.moodTimes() // the moment the session was completed
	if f := formAt(r.a, base.Add(time.Second), 0); f != forms.Semangat {
		t.Fatalf("right after = %s", f)
	}
	if f := formAt(r.a, base.Add(10*time.Second), 20*time.Second); f != forms.Ngopi {
		t.Fatalf("10 s later = %s", f)
	}
	if f := formAt(r.a, base.Add(4*time.Minute), 4*time.Minute); f != forms.Ngopi {
		t.Fatalf("4 min later, no input since the session = %s", f)
	}
	// typing again ends the break
	if f := formAt(r.a, base.Add(4*time.Minute), time.Second); f != forms.Biasa {
		t.Fatalf("typing again = %s", f)
	}
	if f := formAt(r.a, base.Add(5*time.Minute+time.Second), 6*time.Minute); f != forms.Ngantuk {
		t.Fatalf("after the break, away 6 min = %s", f)
	}
}

func TestCancelledOrUnwatchedFocusDoesNotCheer(t *testing.T) {
	r := newFocusRig(t)
	ctx := context.Background()
	s, err := r.a.StartFocus(ctx, 25, "", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	r.tick(5 * time.Minute)
	r.a.CancelFocus(ctx, s.ClientID, false)
	if a, k, c := r.a.moodTimes(); !a.IsZero() || !k.IsZero() || !c.IsZero() {
		t.Fatal("a cancelled session changed the mood")
	}
	r2 := newFocusRig(t) // ran out while the agent was not watching
	if _, err := r2.a.StartFocus(ctx, 25, "", time.Time{}); err != nil {
		t.Fatal(err)
	}
	r2.now = r2.now.Add(time.Hour)
	r2.a.stepFocus(ctx, r2.now)
	if a, _, c := r2.a.moodTimes(); !a.IsZero() || !c.IsZero() {
		t.Fatal("an unwatched session cheered")
	}
}

func TestLevelUpAndFiveDayStreakCheerButOnlyWithTheGameOn(t *testing.T) {
	r := newPetRig(t)
	r.a.petLevelUp([]byte(`{"stage":4,"name":"Semai"}`))
	if a, _, _ := r.a.moodTimes(); !a.Equal(r.now) {
		t.Fatalf("level-up semangat = %v", a)
	}
	if f := formAt(r.a, r.now.Add(2*time.Second), 0); f != forms.Semangat {
		t.Fatalf("form = %s", f)
	}
	if f := formAt(r.a, r.now.Add(6*time.Second), 0); f != forms.Biasa {
		t.Fatalf("after 5 s = %s", f)
	}

	r2 := newPetRig(t)
	r2.a.setPet(&PetState{On: false})
	r2.a.petLevelUp([]byte(`{"stage":5,"name":"Pohon kecil"}`))
	if a, _, _ := r2.a.moodTimes(); !a.IsZero() {
		t.Fatal("cheered with the game off")
	}

	// streaks: only a rise to a multiple of 5 cheers; the first state is a baseline
	r3 := newPetRig(t)
	r3.a.mood = moodState{} // a fresh start
	set := func(n int) { r3.a.setPet(&PetState{On: true, Stage: 3, Streak: n}) }
	set(5) // an old streak seen at the start
	if a, _, _ := r3.a.moodTimes(); !a.IsZero() {
		t.Fatal("cheered for the baseline streak")
	}
	for _, n := range []int{6, 7, 7, 9} {
		set(n)
	}
	if a, _, _ := r3.a.moodTimes(); !a.IsZero() {
		t.Fatal("cheered between multiples")
	}
	set(10)
	if a, _, _ := r3.a.moodTimes(); a.IsZero() {
		t.Fatal("no cheer at 10 days")
	}
	r3.now = r3.now.Add(time.Hour)
	set(10) // the same state again
	set(0)  // broken
	set(5)  // a new streak reaching 5? 0 -> 5 jumps: only a rise counts, and 5 is a multiple
	if a, _, _ := r3.a.moodTimes(); !a.Equal(r3.now) {
		t.Fatalf("a new 5-day streak did not cheer: %v", a)
	}
}

func TestCriticalBatteryStartlesButAWarningDoesNot(t *testing.T) {
	r := newBatteryRig(t)
	r.look(onBattery(20)) // the first warning
	if _, k, _ := r.a.moodTimes(); !k.IsZero() {
		t.Fatal("startled by the plain warning")
	}
	r.now = r.now.Add(time.Hour)
	r.look(onBattery(10))
	_, k, _ := r.a.moodTimes()
	if k.IsZero() {
		t.Fatal("not startled by the critical warning")
	}
	if f := formAt(r.a, k.Add(time.Second), 0); f != forms.Kaget {
		t.Fatalf("form = %s", f)
	}
	if f := formAt(r.a, k.Add(5*time.Second), 0); f != forms.Biasa {
		t.Fatalf("after the scare = %s", f)
	}
}

func TestBatteryWarningSuppressedByTheGateDoesNotStartle(t *testing.T) {
	r := newBatteryRig(t)
	r.a.override = "" // (no override); the gate: quiet hours at 23:00
	r.now = time.Date(2026, 11, 30, 23, 0, 0, 0, time.UTC)
	r.look(onBattery(8))
	if _, k, _ := r.a.moodTimes(); !k.IsZero() {
		t.Fatal("startled although the warning was held back")
	}
}

func TestEcoModeRestsTheCharacterOnFullScreenLockOrBatterySaver(t *testing.T) {
	a, fn := ambientRig(t)
	power := &fakePower{st: PowerStatus{HasBattery: true, Percent: 80}}
	a.Power = power
	if a.EcoMode() {
		t.Fatal("eco on a normal screen")
	}
	for _, st := range []NotifState{NotifBusy, NotifD3DFullScr, NotifPresentation, NotifNotPresent} {
		fn.st = st
		if !a.EcoMode() {
			t.Errorf("not eco while Windows says %d", st)
		}
	}
	fn.st = NotifQuietTime // quiet time is no reason to stop animating
	if a.EcoMode() {
		t.Error("eco in quiet time")
	}
	fn.st, fn.err = NotifAccepts, errTest
	if a.EcoMode() {
		t.Error("eco although Windows could not say")
	}
	fn.err = nil
	power.st.BatterySaver = true
	if !a.EcoMode() {
		t.Error("not eco with battery saver")
	}
	power.err = errTest // a failing power read must not turn eco on or off by itself
	power.st.BatterySaver = false
	if a.EcoMode() {
		t.Error("eco on a failed power read")
	}
	// manual do-not-disturb holds bubbles back but the character keeps moving
	a2, _ := ambientRig(t)
	until := time.Now().Add(time.Hour)
	a2.setAmbient(&until, "")
	if a2.EcoMode() {
		t.Error("eco because of /dnd")
	}
}

var errTest = errors.New("test")
