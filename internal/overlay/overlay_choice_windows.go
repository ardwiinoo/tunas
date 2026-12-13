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
	joke bool // a daily joke: its timer stops while the cursor is on it
}

// SayJoke shows a daily joke as a bubble for d; the time stops while the cursor is
// on it. Safe from any goroutine.
func (o *Overlay) SayJoke(text string, d time.Duration) {
	select {
	case o.sayCh <- sayMsg{text: text, d: d, joke: true}:
	default:
	}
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
			if m.joke {
				o.p.SayJoke(m.text, m.d, now)
			} else {
				o.p.Say(m.text, m.d, now)
			}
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
	return (o.tray.State.CharacterAlways || o.focusRunning() || o.p.Watering(time.Now()) || o.p.Dancing()) && !o.charHidden && !o.CharacterOff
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
	if o.OnClickJoke != nil { // one click in a few brings a joke (the agent decides)
		o.OnClickJoke(now)
	}
	o.sync(now)
}

// idleFrameSkipped reports whether this frame can be skipped (see
// Presenter.IdleFrameSkipped); it notes the time of a frame that is drawn.
func (o *Overlay) idleFrameSkipped(now time.Time) bool {
	if o.p.IdleFrameSkipped(now, o.motionAt, o.formStart, o.lastIdleDraw, o.cal != nil, o.eco) {
		return true
	}
	o.lastIdleDraw = now
	return false
}

// updateEco reads the eco state now and then (not on every tick).
func (o *Overlay) updateEco(now time.Time) {
	if o.Eco == nil || now.Sub(o.ecoChecked) < ecoCheckEvery {
		return
	}
	o.ecoChecked = now
	o.eco = o.Eco()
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
	case o.sayCh <- sayMsg{text: text, d: d, hop: true}:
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

type jokeImgMsg struct {
	data []byte
	d    time.Duration // how long it stays (0 = the default)
}

// ShowImage shows the picture of a joke (JPEG or PNG bytes) for d. Safe from any
// goroutine; it is dropped when the character is busy or a picture is up.
func (o *Overlay) ShowImage(data []byte, d time.Duration) {
	select {
	case o.imgCh <- jokeImgMsg{data: data, d: d}:
	default:
	}
}

// drainJoke takes a waiting joke picture when the character is free for it.
func (o *Overlay) drainJoke(now time.Time) {
	for {
		select {
		case m := <-o.imgCh:
			if o.canvas == nil {
				o.place() // the picture is scaled for the screen it will be shown on
			}
			busy := o.charHidden || o.CharacterOff || o.cal != nil || o.p.State != Idle || o.p.Watering(now) || o.canvas == nil
			o.jokeImg.Offer(m.data, o.scale, now, busy, o.bsize.W, m.d)
		default:
			return
		}
	}
}

// tickJokeImage closes the picture after 10 s or when Esc is pressed. The state
// of the Esc key is read (GetAsyncKeyState) only while a picture is up; no key
// is taken from anybody and nothing typed is looked at.
func (o *Overlay) tickJokeImage(now time.Time) {
	if !o.jokeImg.Active() {
		return
	}
	esc, _, _ := pGetAsyncKeyState.Call(vkEscape)
	o.jokeImg.Tick(now, esc&0x8000 != 0, o.hover.OnBubble())
}
