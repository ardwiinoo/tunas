package overlay

import "time"

// OpenChatWith opens the text box with text already typed ("/lembur " from
// the tray item, "/lembur selesai " after "Ubah jam"). It does nothing while
// a request is pending or another question waits for its answer.
func (p *Presenter) OpenChatWith(text string, now time.Time) {
	if p.Waiting() || p.State == Confirm || p.State == WorklogSaving {
		return
	}
	p.OnHotkey(now)
	if p.Typing() && p.State == Input {
		p.Draft = ""
		p.Type([]rune(text), now)
	}
}
