package jokecmd

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/ardwiinoo/tunas/internal/jokes"
)

type settings struct {
	mu     sync.Mutex
	values map[string]any
	writes []string
}

func (s *settings) GetSetting(_ context.Context, key string, dst any) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.values[key]
	if !ok {
		return false, nil
	}
	b, _ := json.Marshal(v)
	return true, json.Unmarshal(b, dst)
}

func (s *settings) SetSetting(_ context.Context, key string, value any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.values == nil {
		s.values = map[string]any{}
	}
	s.values[key] = value
	s.writes = append(s.writes, key)
	return nil
}

type source struct {
	text    string
	textOut string
	img     jokes.Image
	imgOut  string
}

func (f *source) Text(context.Context) (string, string)       { return f.text, f.textOut }
func (f *source) Image(context.Context) (jokes.Image, string) { return f.img, f.imgOut }

func rig() (*Service, *settings, *source) {
	st := &settings{}
	src := &source{text: "satu candaan", textOut: jokes.OK, img: jokes.Image{Data: []byte{0x89, 'P', 'N', 'G', 1}, Type: "image/png"}, imgOut: jokes.OK}
	return &Service{Jokes: &jokes.Service{Source: src, Settings: st}, Pick: func(int) int { return 0 }}, st, src
}

func TestShowAndSetTheMode(t *testing.T) {
	s, st, _ := rig()
	ctx := context.Background()
	r := s.Command(ctx, "")
	if !strings.Contains(r.Text, "teks") || len(r.Rows) != 2 || len(r.Rows[0])+len(r.Rows[1]) != 4 {
		t.Fatalf("status = %+v", r)
	}
	var texts []string
	for _, row := range r.Rows {
		for _, b := range row {
			texts = append(texts, b.Text)
			if len(b.Data) > 64 || !strings.HasPrefix(b.Data, "jk:") {
				t.Errorf("callback data %q", b.Data)
			}
		}
	}
	for _, want := range []string{"🚫 Mati", "• 💬 Teks", "🖼 Gambar", "🎲 Campur"} {
		found := false
		for _, x := range texts {
			found = found || x == want
		}
		if !found {
			t.Errorf("no button %q in %v", want, texts)
		}
	}
	for _, m := range jokes.Modes {
		r := s.Command(ctx, " "+strings.ToUpper(m)+" ")
		if !strings.Contains(r.Text, "diubah") || !strings.Contains(r.Text, m+":") {
			t.Errorf("/jokes %s = %q", m, r.Text)
		}
		if got := s.Jokes.Mode(ctx); got != m {
			t.Errorf("mode %s -> %s", m, got)
		}
	}
	if r := s.Command(ctx, "acak"); r.Text != Usage {
		t.Errorf("unknown = %q", r.Text)
	}
	for _, k := range st.writes {
		if k != "jokes.mode" {
			t.Fatalf("a write to %q", k)
		}
	}
}

func TestMentionsPicturesAreNotCurated(t *testing.T) {
	s, _, _ := rig()
	for _, m := range []string{"gambar", "campur"} {
		if r := s.Command(context.Background(), m); !strings.Contains(r.Text, "tidak dikurasi") {
			t.Errorf("%s: %q", m, r.Text)
		}
	}
}

func TestButtons(t *testing.T) {
	s, st, _ := rig()
	ctx := context.Background()
	r, ok := s.Callback(ctx, "jk:gambar")
	if !ok || r.Toast != "Mode gambar" || !strings.Contains(r.Text, "gambar:") || s.Jokes.Mode(ctx) != "gambar" {
		t.Fatalf("callback = %+v %v", r, ok)
	}
	if r, ok := s.Callback(ctx, "jk:naga"); !ok || !r.Keep || s.Jokes.Mode(ctx) != "gambar" {
		t.Fatalf("a bad mode: %+v %v", r, ok)
	}
	for _, other := range []string{"st:all", "dv:x", "", "jk", "xjk:mati"} {
		if _, ok := s.Callback(ctx, other); ok {
			t.Errorf("%q taken by jokes", other)
		}
	}
	if len(st.writes) != 1 {
		t.Fatalf("writes = %v", st.writes)
	}
}

func TestSample(t *testing.T) {
	s, st, src := rig()
	ctx := context.Background()
	if r := s.Command(ctx, "tes"); r.Text != "satu candaan" || len(r.Photo) != 0 {
		t.Fatalf("text sample = %+v", r)
	}
	src.textOut = jokes.Timeout // a failing source: a default sentence, no error text
	r := s.Command(ctx, "tes")
	if r.Text != jokes.Defaults()[0] || strings.Contains(strings.ToLower(r.Text), "gagal") || strings.Contains(strings.ToLower(r.Text), "error") {
		t.Fatalf("failed sample = %q", r.Text)
	}
	s.Command(ctx, "gambar")
	r = s.Command(ctx, "tes")
	if len(r.Photo) == 0 || r.Photo[0] != 0x89 || strings.Contains(r.Text, "http") {
		t.Fatalf("picture sample = %+v", r)
	}
	src.imgOut = jokes.BadImage
	r = s.Command(ctx, "tes")
	if len(r.Photo) != 0 || r.Text == "" || strings.Contains(strings.ToLower(r.Text), "error") {
		t.Fatalf("failed picture sample = %+v", r)
	}
	s.Command(ctx, "mati")
	if r := s.Command(ctx, "tes"); !strings.Contains(r.Text, "mati") {
		t.Fatalf("sample while off = %q", r.Text)
	}
	for _, k := range st.writes {
		if k != "jokes.mode" {
			t.Fatalf("a write to %q", k)
		}
	}
}

func TestFromTheBubble(t *testing.T) {
	s, _, _ := rig()
	ctx := context.Background()
	if got := s.Text(ctx, ""); !strings.Contains(got, "teks") {
		t.Errorf("view = %q", got)
	}
	if got := s.Text(ctx, "campur"); !strings.Contains(got, "campur") || s.Jokes.Mode(ctx) != "campur" {
		t.Errorf("set = %q", got)
	}
	if got := s.Text(ctx, "tes"); !strings.Contains(got, "Telegram") {
		t.Errorf("tes = %q", got)
	}
	if got := s.Text(ctx, "x"); got != Usage {
		t.Errorf("usage = %q", got)
	}
}
