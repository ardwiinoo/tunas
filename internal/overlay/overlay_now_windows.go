//go:build windows

package overlay

import "time"

// nowMsg is a now-playing card waiting for the UI thread. It lives in memory only.
type nowMsg struct {
	title, artist string
	cover         []byte
	npSeconds     int
	force         bool // "/np" or the tray: it waits for the bubble in front of it instead of being skipped
}

// nowWait is how long a forced card waits for the bubble in front of it.
const nowWait = 20 * time.Second

// ShowNowPlaying shows the card of the song for npSeconds (3..15). Safe from any goroutine. An
// automatic card (force false) is skipped when another bubble, a question or a picture is up;
// a forced one waits for it for a while.
func (o *Overlay) ShowNowPlaying(title, artist string, cover []byte, npSeconds int, force bool) {
	select {
	case o.nowCh <- nowMsg{title: title, artist: artist, cover: cover, npSeconds: npSeconds, force: force}:
	default:
	}
}

// drainNow takes a waiting card when the character is free for it (the same rule as a joke picture).
func (o *Overlay) drainNow(now time.Time) {
	for {
		select {
		case m := <-o.nowCh:
			// a card that cannot be shown now waits for the character (a newer song replaces it)
			o.nowPend, o.nowPendSince = &m, time.Time{}
		default:
			if m := o.nowPend; m != nil {
				if o.offerNow(*m, now) || now.Sub(o.nowPendAt(m, now)) > nowWait {
					o.nowPend, o.nowPendSince = nil, time.Time{}
				}
			}
			return
		}
	}
}

// nowPendAt is when the forced card began to wait.
func (o *Overlay) nowPendAt(_ *nowMsg, now time.Time) time.Time {
	if o.nowPendSince.IsZero() {
		o.nowPendSince = now
	}
	return o.nowPendSince
}

func (o *Overlay) offerNow(m nowMsg, now time.Time) bool {
	if o.canvas == nil {
		o.place() // the card is made for the screen it will be shown on
	}
	busy := o.charHidden || o.CharacterOff || o.cal != nil || o.p.State != Idle || o.p.Watering(now) || o.canvas == nil || o.face == nil || o.jokeImg.Active()
	if busy {
		return false
	}
	animate := !o.p.NoAnimations && !o.eco
	card, d := NewNowCard(m.title, m.artist, m.cover, o.scale, now, animate, m.npSeconds, o.face, o.measure)
	return o.jokeImg.OfferCard(card, now, false, d)
}
