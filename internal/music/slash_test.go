package music

import (
	"context"
	"strings"
	"testing"
)

func TestSlashSaysWhatPlaysOrWhyNothingDoes(t *testing.T) {
	s, fs, _ := rig(t)
	ctx := context.Background()
	if got := s.Slash(ctx, "np", ""); !strings.Contains(got, "belum tersambung") {
		t.Fatalf("%q", got)
	}
	fs.set(song("spotify:track:1", "Judul", true))
	s.poll()
	if got := s.Slash(ctx, "musik", ""); !strings.Contains(got, "Judul · Artis Rahasia") {
		t.Fatalf("%q", got)
	}
	if !IsSlash("np") || IsSlash("play") {
		t.Fatal("only the names of the watcher")
	}
}
