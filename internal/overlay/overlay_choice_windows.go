//go:build windows

package overlay

import (
	"context"
	"math/rand/v2"
	"time"

	"github.com/ardwiinoo/tunas/internal/agent"
)

// choiceTTL is how long a question waits for a free bubble before it is dropped.
const choiceTTL = 5 * time.Minute

type pendingChoice struct {
	ask     ChoiceAsk
	expires time.Time
}

// Ask shows a question with keyed answers. Safe from any goroutine; the UI
// thread shows it when the bubble is free (and drops it after a few minutes).
func (o *Overlay) Ask(a ChoiceAsk) {
	select {
	case o.choiceCh <- a:
	default:
	}
}

func (o *Overlay) drainChoice(now time.Time) {
	for {
		select {
		case a := <-o.choiceCh:
			o.choiceWait = append(o.choiceWait, pendingChoice{ask: a, expires: now.Add(choiceTTL)})
			continue
		default:
		}
		break
	}
	if len(o.choiceWait) == 0 {
		return
	}
	pc := o.choiceWait[0]
	switch {
	case now.After(pc.expires) || o.charHidden || o.CharacterOff || o.cal != nil:
		if now.After(pc.expires) || o.charHidden || o.CharacterOff {
			o.log.Debug("choice question dropped", "kind", pc.ask.Kind)
			o.choiceWait = o.choiceWait[1:]
		}
	case o.p.ChoiceDue(pc.ask, now):
		o.choiceWait = o.choiceWait[1:]
	}
}

// OpenChat opens the chat box with text typed in. Safe from any goroutine.
func (o *Overlay) OpenChat(text string) {
	select {
	case o.chatCh <- text:
	default:
	}
}

func (o *Overlay) drainChat(now time.Time) {
	for {
		select {
		case text := <-o.chatCh:
			if o.charHidden || o.CharacterOff {
				continue
			}
			o.p.OpenChatWith(text, now)
			o.sync(now)
			pSetForegroundWindow.Call(o.hwnd) //nolint:errcheck
		default:
			return
		}
	}
}

type sayMsg struct {
	text string
	d    time.Duration
	hop  bool // with a small jump (a cheer)
}

// Say shows a short text bubble for d. Safe from any goroutine.
func (o *Overlay) Say(text string, d time.Duration) {
	select {
	case o.sayCh <- sayMsg{text: text, d: d}:
	default:
	}
}

func (o *Overlay) drainSay(now time.Time) {
	for {
		select {
		case m := <-o.sayCh:
			if o.charHidden || o.CharacterOff || o.cal != nil {
				continue
			}
			o.p.Say(m.text, m.d, now)
			if m.hop && !o.p.NoAnimations {
				o.p.hopAt = now
			}
		default:
			return
		}
	}
}

// SetClickLines gives the sentences a click on the character can bring up.
func (o *Overlay) SetClickLines(lines []string) { o.p.SetClickLines(lines) }

// idleCharacter reports whether the character stays on screen with nothing to say
// ("Karakter selalu tampil"), so that it can be clicked.
func (o *Overlay) idleCharacter() bool {
	return (o.tray.State.CharacterAlways || o.focusRunning() || o.p.Watering(time.Now())) && !o.charHidden && !o.CharacterOff
}

// clickHit says what a mouse message at lp (client pixels) landed on.
func (o *Overlay) clickHit(lp uintptr) Hit {
	x, y := float64(int16(lp&0xFFFF))/o.scale, float64(int16(lp>>16))/o.scale
	return o.scene.HitTest(x, y)
}

// reactToClick makes the character react to a left click (hop, blink or a line).
func (o *Overlay) reactToClick(now time.Time) {
	switch o.p.Click(now, rand.IntN) {
	case ReactBlink:
		o.motionAt = now // the idle wiggle includes a blink
	case ReactNone:
		return
	}
	o.sync(now)
}

// idleFrameInterval is how often the lone idle character is redrawn (a slow
// sway does not need the 15 fps of a bubble being typed out).
const idleFrameInterval = 150 * time.Millisecond

// idleFrameSkipped reports whether this frame can be skipped: only the idle
// character is up, nothing is moving because of a click or a form change.
func (o *Overlay) idleFrameSkipped(now time.Time) bool {
	if o.p.State != Idle || o.cal != nil || o.p.NoAnimations {
		return false
	}
	if now.Sub(o.p.hopAt) < 2*HopFor || now.Sub(o.motionAt) < 1500*time.Millisecond || now.Sub(o.p.lastReact) < 1500*time.Millisecond {
		return false
	}
	if now.Sub(o.lastIdleDraw) < idleFrameInterval {
		return true
	}
	o.lastIdleDraw = now
	return false
}

// focusRunning reports whether a focus session is going (the agent says so).
func (o *Overlay) focusRunning() bool {
	if o.FocusProgress == nil {
		return false
	}
	_, ok := o.FocusProgress(time.Now())
	return ok
}

// Cheer shows a short text and a small hop (a focus session finished).
// Safe from any goroutine.
func (o *Overlay) Cheer(text string, d time.Duration) {
	select {
	case o.sayCh <- sayMsg{text, d, true}:
	default:
	}
}

// runSlash runs a slash command from a menu item the way the bubble does.
func (o *Overlay) runSlash(cmd, args string) {
	if o.tray.Host == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(o.ctx, 15*time.Second)
		defer cancel()
		r, err := o.tray.Host.Command(ctx, cmd, args)
		if err != nil {
			o.log.Info("menu command failed", "cmd", cmd, "err", err)
			return
		}
		o.Say(agent.PlainText(r.Text), 6*time.Second)
	}()
}

// SetPet tells the overlay the watering game's state: on, and the growth stage.
// Safe from any goroutine.
func (o *Overlay) SetPet(on bool, stage int) {
	o.petOn.Store(on)
	if !on {
		stage = 0 // the game off shows the plain Tunas
	}
	o.petStage.Store(int32(stage))
}

// WaterAnim plays the watering animation. Safe from any goroutine.
func (o *Overlay) WaterAnim() {
	select {
	case o.waterCh <- struct{}{}:
	default:
	}
}

func (o *Overlay) drainWater(now time.Time) {
	o.p.SetStage(int(o.petStage.Load()))
	for {
		select {
		case <-o.waterCh:
			if o.charHidden || o.CharacterOff {
				continue
			}
			o.p.StartWater(now)
		default:
			return
		}
	}
}
