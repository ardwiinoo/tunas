package kb

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"
)

// Drafts are the entries waiting for the owner's "Simpan" after the preview. They
// live in memory only: at most 5, each for 10 minutes, and a restart of the server
// forgets them.
const (
	MaxDrafts = 5
	DraftTTL  = 10 * time.Minute
)

// Draft errors.
var (
	ErrDraftGone  = errors.New("draf sudah kedaluwarsa atau hilang (server dimulai ulang?); kirim ulang isiannya")
	ErrDraftOwner = errors.New("draf ini bukan milik chat ini")
)

// Draft is an entry that was redacted and shown, not yet saved.
type Draft struct {
	ID      string
	Owner   int64 // the chat that made it; only that chat may save it
	Edit    int64 // 0 for a new entry, else the id of the entry being changed
	Content Content
	Summary Summary
	Data    string // a short text kept with the draft by another user of Drafts (the time picker keeps the text of a reminder here)
	Created time.Time
}

// Drafts is the set of drafts.
type Drafts struct {
	Now func() time.Time // nil = time.Now

	mu   sync.Mutex
	list []*Draft
}

func (d *Drafts) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// purge drops the drafts that are too old (d.mu held).
func (d *Drafts) purge() {
	now := d.now()
	keep := d.list[:0]
	for _, x := range d.list {
		if now.Sub(x.Created) < DraftTTL {
			keep = append(keep, x)
		}
	}
	d.list = keep
}

// Put stores a draft and returns its id (8 hexadecimal characters, random). With
// 5 drafts already, the oldest is dropped.
func (d *Drafts) Put(x Draft) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.purge()
	var b [4]byte
	for {
		_, _ = rand.Read(b[:])
		x.ID = hex.EncodeToString(b[:])
		if d.find(x.ID) < 0 {
			break
		}
	}
	x.Created = d.now()
	for len(d.list) >= MaxDrafts {
		d.list = d.list[1:]
	}
	c := x
	d.list = append(d.list, &c)
	return x.ID
}

func (d *Drafts) find(id string) int {
	for i, x := range d.list {
		if x.ID == id {
			return i
		}
	}
	return -1
}

// Get returns a draft without removing it (ErrDraftGone when it is not there or too
// old, ErrDraftOwner for another chat).
func (d *Drafts) Get(owner int64, id string) (Draft, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.purge()
	i := d.find(id)
	if i < 0 {
		return Draft{}, ErrDraftGone
	}
	if d.list[i].Owner != owner {
		return Draft{}, ErrDraftOwner
	}
	return *d.list[i], nil
}

// Take returns a draft and removes it: a second "Simpan" finds nothing.
func (d *Drafts) Take(owner int64, id string) (Draft, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.purge()
	i := d.find(id)
	if i < 0 {
		return Draft{}, ErrDraftGone
	}
	x := *d.list[i]
	if x.Owner != owner {
		return Draft{}, ErrDraftOwner
	}
	d.list = append(d.list[:i], d.list[i+1:]...)
	return x, nil
}

// Discard removes a draft (the "Batal" button); it reports whether there was one.
func (d *Drafts) Discard(owner int64, id string) bool {
	_, err := d.Take(owner, id)
	return err == nil
}

// Len is the number of drafts that are still valid.
func (d *Drafts) Len() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.purge()
	return len(d.list)
}
