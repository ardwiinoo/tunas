//go:build windows

package overlay

import "time"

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
}

// Say shows a short text bubble for d. Safe from any goroutine.
func (o *Overlay) Say(text string, d time.Duration) {
	select {
	case o.sayCh <- sayMsg{text, d}:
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
		default:
			return
		}
	}
}
