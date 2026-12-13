//go:build windows

package overlay

import (
	"context"
	"fmt"
	"time"
	"unicode/utf16"
)

// Windows glue of the music card (PRD 22e). It follows the calendar card: the card replaces the
// character while it is up, takes the keyboard (the window is activated when it opens, like the
// calendar), closes with Esc, the close button, the hotkey or "/music" again. The model
// (musiccard.go) decides what a key or a click means; requests go out off the UI thread and their
// results come back through muCh. Nothing of a song is logged.

const (
	muTick      = 250 * time.Millisecond // the card is refreshed at most four times a second
	muQueueEach = 20 * time.Second       // the queue is asked again now and then, only while the card is open
)

type muResultKind int

const (
	muResSearch muResultKind = iota
	muResPlay
	muResQueue
	muResCover
)

type muResult struct {
	kind  muResultKind
	rows  []MusicRow
	msg   string
	note  string
	ok    bool
	add   bool // the answer of an "add": its busy state ends
	cover []byte
	url   string
}

// IsMusicCommand reports whether chat input is "/music" or "/musik" alone (opens the music card).
func IsMusicCommand(s string) bool {
	name, args, ok := SlashCommand(s)
	return ok && args == "" && (name == "music" || name == "musik")
}

// openMusic shows the card, or closes it when it is up (/music again).
func (o *Overlay) openMusic(now time.Time) {
	if o.mc != nil {
		o.closeMusic(now)
		return
	}
	if o.Music == nil {
		o.p.Note("Musik belum diatur: isi spotify.client_id di config agen.", now)
		o.sync(now)
		return
	}
	o.p.Dismiss(now)
	o.jokeImg.Close()
	o.mc = NewMusicCard()
	MusicFrames.Reset()
	o.mcQueue, o.mcNote, o.mcCover, o.mcCoverURL = nil, "", nil, ""
	o.mcSig, o.mcTickAt, o.mcQueueAt = "", time.Time{}, time.Time{}
	o.mc.Update(o.Music.Snapshot())
	o.musicQueue()
	o.sync(now)
	pSetForegroundWindow.Call(o.hwnd) //nolint:errcheck
}

func (o *Overlay) closeMusic(now time.Time) {
	if o.mc == nil {
		return
	}
	o.mc = nil
	o.mcCover.Release()
	o.mcCover, o.mcQueue = nil, nil
	o.sync(now)
}

// musicRun carries out a request off the UI thread.
func (o *Overlay) musicRun(f func(ctx context.Context) muResult) {
	go func() {
		ctx, cancel := context.WithTimeout(o.ctx, 15*time.Second)
		defer cancel()
		res := f(ctx)
		select {
		case o.muCh <- res:
		case <-o.ctx.Done():
		}
	}()
}

func (o *Overlay) musicQueue() {
	o.mcQueueAt = time.Now()
	m := o.Music
	o.musicRun(func(ctx context.Context) muResult {
		rows, note, ok := m.QueueRows(ctx)
		return muResult{kind: muResQueue, rows: rows, note: note, ok: ok}
	})
}

// musicRequest does what the model asked for.
func (o *Overlay) musicRequest(r MuReq, now time.Time) {
	m := o.Music
	if r.Kind != MuNone && o.mc != nil && !o.mcGate.Allow(r, now) {
		return // the same action a moment ago: it is one action
	}
	if (r.Kind == MuAdd || r.Kind == MuPlay) && o.mc != nil {
		if o.mc.Busy(r.Kind, r.Row.URI) {
			return // its answer has not come
		}
		o.mc.SetBusy(r.Kind, r.Row.URI)
	}
	switch r.Kind {
	case MuClose:
		o.closeMusic(now)
		return
	case MuSearch:
		text := r.Text
		o.musicRun(func(ctx context.Context) muResult {
			rows, msg := m.Search(ctx, text)
			return muResult{kind: muResSearch, rows: rows, msg: msg}
		})
	case MuPlay:
		row := r.Row
		o.musicRun(func(ctx context.Context) muResult { return muResult{kind: muResPlay, msg: m.PlayRow(ctx, row)} })
	case MuAdd:
		row := r.Row
		o.musicRun(func(ctx context.Context) muResult {
			msg := m.AddRow(ctx, row)
			rows, note, ok := m.QueueRows(ctx) // the queue shows the song that was added
			return muResult{kind: muResQueue, rows: rows, note: note, ok: ok, msg: msg, add: true}
		})
	case MuToggle:
		m.Do(CmdMusicToggle)
	case MuNext:
		m.Do(CmdMusicNext)
	case MuPrev:
		m.Do(CmdMusicPrev)
	case MuReclaim:
		m.Do(CmdMusicReclaim)
	case MuRemove:
		uri := ""
		if r.Pct >= 0 && r.Pct < len(o.mcQueue) {
			uri = o.mcQueue[r.Pct].URI
		}
		if msg := m.RemoveRow(r.Pct, uri); msg != "" {
			o.mc.Say(msg)
		} else {
			if r.Pct < len(o.mcQueue) { // the row goes at once; the list is read again behind it
				o.mcQueue = append(o.mcQueue[:r.Pct:r.Pct], o.mcQueue[r.Pct+1:]...)
				o.mc.Snap.Queue = o.mcQueue
			}
			o.mc.ShowUndo()
			o.musicQueue()
		}
	case MuClear:
		m.ClearQueue()
		o.mc.HideUndo()
		o.mcQueue, o.mc.Snap.Queue = nil, nil
		o.musicQueue()
	case MuUndo:
		m.UndoRemove()
		o.mc.HideUndo()
		o.musicQueue()
	case MuShuffle:
		m.Do(CmdMusicShuffle)
	case MuRepeat:
		m.Do(CmdMusicRepeat)
	case MuConnect:
		m.Do(CmdMusicConnect)
	case MuDisconnect:
		m.Do(CmdMusicClose)
	case MuVolume:
		m.SetVolume(r.Pct)
		o.mc.Snap.Volume = r.Pct // the bar follows the pointer at once
	}
	o.mcSig = "" // drawn again
}

// drainMusic applies the finished requests.
func (o *Overlay) drainMusic(now time.Time) {
	for {
		select {
		case r := <-o.muCh:
			if o.mc == nil {
				continue
			}
			switch r.kind {
			case muResSearch:
				o.mc.SetResults(r.rows, r.msg)
			case muResPlay:
				o.mc.ClearBusy()
				o.mc.Say(r.msg)
			case muResQueue:
				if r.ok {
					o.mcQueue, o.mcNote = r.rows, r.note
				}
				if r.msg != "" || r.add {
					o.mc.ClearBusy()
				}
				o.mc.Say(r.msg)
			case muResCover:
				if r.url == o.mcCoverURL && len(r.cover) > 0 && o.scale > 0 {
					if c, err := NewImageCardMax(r.cover, o.scale, now, 72, 72); err == nil {
						o.mcCover.Release()
						o.mcCover = c
					}
				}
			}
			o.mcSig = ""
		default:
			return
		}
	}
}

// tickMusic keeps the card up to date: a snapshot from memory every 250 ms, a whole drawing only when
// something that shows has changed (or the clock of the song passed a second), otherwise only the two
// bars, which cost no allocation.
func (o *Overlay) tickMusic(now time.Time) {
	if o.mc == nil || o.canvas == nil || o.face == nil {
		return
	}
	if now.Sub(o.mcTickAt) < muTick {
		return
	}
	o.mcTickAt = now
	snap := o.Music.Snapshot()
	snap.Queue, snap.QueueNote = o.mcQueue, o.mcNote
	if snap.CoverURL != o.mcCoverURL {
		o.mcCoverURL = snap.CoverURL
		o.mcCover.Release()
		o.mcCover = nil
		if url, m := snap.CoverURL, o.Music; url != "" {
			o.musicRun(func(ctx context.Context) muResult {
				return muResult{kind: muResCover, url: url, cover: m.Cover(ctx, url)}
			})
		}
		o.mcTitle = snap.Title
		o.musicQueue() // the song changed: the queue moved on
	} else if now.Sub(o.mcQueueAt) > muQueueEach || snap.Title != o.mcTitle {
		o.mcTitle = snap.Title // same cover, next song: the queue moved on too
		o.musicQueue()
	}
	o.mc.Update(snap)
	sig := fmt.Sprintf("%v|%v|%s|%s|%d|%d|%v|%d|%d|%v%v%v|%v|%s", snap.Conn, snap.Paused, snap.Title, snap.Artist, snap.Volume, len(snap.Queue),
		snap.HasTrack, int64(snap.Position(now)/time.Second), o.mc.State, snap.Taken, snap.Silent, snap.GaveUp, snap.Shuffle, snap.Repeat)
	sig += fmt.Sprintf("|%d|%d|%v|%v", o.mc.HoverRow(), o.mc.SelRow(), o.mc.UndoShowing(), o.mc.ClearAsking())
	if sig != o.mcSig {
		o.mcSig = sig
		o.render(now)
		return
	}
	DrawMusicBar(o.canvas.Img, o.mc, o.scale, now)
	o.present()
}

// drawMusic puts the card in the bottom centre of the window, as a picture card is placed.
func (o *Overlay) drawMusic(now time.Time) {
	o.mc.OX = (float64(o.winW) - MuW) / 2
	o.mc.OY = float64(o.winH) - MuH - muMargin
	t0 := time.Now()
	DrawMusic(o.canvas, o.mc, o.mcCover, o.face, o.measure, o.scale, now)
	t1 := time.Now()
	o.present()
	t2 := time.Now()
	part := "draw"
	if t2.Sub(t1) > t1.Sub(t0) {
		part = "present"
	}
	MusicFrames.Add(part, t2.Sub(t0))
}

// musicChar is a typed character with the card up.
func (o *Overlay) musicChar(u uint16, repeat bool, now time.Time) {
	if repeat && (u == 0x0D || u == 0x20 || u == 0x1B) {
		return // a held key is one press: Enter, Space and Esc do not repeat
	}
	var req MuReq
	switch {
	case u == 0x16: // Ctrl+V
		if text, err := readClipboard(); err == nil {
			o.mc.Paste(text)
		}
	case u == 0x0D:
		req = o.mc.Key(MuEnter)
	case u == 0x1B:
		req = o.mc.Key(MuEsc)
	case u == 0x08:
		req = o.mc.Key(MuBackspace)
	case u == 0x09:
		req = o.mc.Key(MuTab)
	case u == 0x20:
		req = o.mc.Key(MuSpace)
	case utf16.IsSurrogate(rune(u)) && o.surrogate == 0:
		o.surrogate = u
		return
	case o.surrogate != 0:
		o.mc.Type([]rune{utf16.DecodeRune(rune(o.surrogate), rune(u))})
		o.surrogate = 0
	default:
		o.mc.Type([]rune{rune(u)})
	}
	o.musicRequest(req, now)
	o.mcSig = ""
	if o.mc != nil {
		o.sync(now)
	}
}

func (o *Overlay) musicKeyDown(vk uintptr, repeat bool, now time.Time) {
	switch vk {
	case vkDelete:
		if repeat {
			return // a held Delete removes one song, not the whole queue
		}
		o.musicRequest(o.mc.Key(MuDelete), now)
	case vkUp:
		o.mc.Key(MuUp)
	case vkDown:
		o.mc.Key(MuDown)
	default:
		return
	}
	o.mcSig = ""
	o.sync(now)
}

// musicPointer turns the lParam of a mouse message into the logical px of the card.
func (o *Overlay) musicPointer(lp uintptr) (x, y float64) {
	return o.mc.PointerAt(float64(int16(lp&0xFFFF)), float64(int16(lp>>16)), o.scale)
}

func (o *Overlay) musicClick(lp uintptr, now time.Time) {
	x, y := o.musicPointer(lp)
	o.musicRequest(o.mc.Click(x, y), now)
	if o.mc != nil {
		o.mcSig = ""
		o.sync(now)
	}
}

// musicClickUp is the release of the mouse button: the buttons act now.
func (o *Overlay) musicClickUp(lp uintptr, now time.Time) {
	x, y := o.musicPointer(lp)
	req := o.mc.ClickUp(x, y)
	o.mc.Release()
	o.musicRequest(req, now)
	if o.mc != nil {
		o.mcSig = ""
		o.sync(now)
	}
}

func (o *Overlay) musicDrag(lp uintptr, now time.Time) {
	x, y := o.musicPointer(lp)
	if r := o.mc.Drag(x, y); r.Kind != MuNone {
		o.musicRequest(r, now)
		o.render(now)
	} else if o.mc.q.swipe.Active() {
		o.render(now) // the row follows the pointer
	}
}
