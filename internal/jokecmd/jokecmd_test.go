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
	if !strings.Contains(r.Text, "teks") || len(r.Rows) != 3 || len(r.Rows[0])+len(r.Rows[1]) != 4 {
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

func TestTimingSubcommands(t *testing.T) {
	s, st, _ := rig()
	ctx := context.Background()
	for args, wantLead := range map[string]string{
		"lama cepat":      "Lama tampil diubah.",
		"LAMA  Lama":      "Lama tampil diubah.",
		"pagi mati":       "Candaan setelah sapaan pagi diubah.",
		"pagi nyala":      "Candaan setelah sapaan pagi diubah.",
		"jam 15:00 10:30": "Jam tambahan diubah.",
		"jam mati":        "Jam tambahan dimatikan.",
		"klik 0":          "Peluang klik diubah.",
		"klik 100":        "Peluang klik diubah.",
		"batas 1":         "Batas harian diubah.",
		"batas 50":        "Batas harian diubah.",
	} {
		r := s.Command(ctx, args)
		if !strings.HasPrefix(r.Text, wantLead) || len(r.Rows) != 3 {
			t.Errorf("/jokes %s = %q (%d rows)", args, r.Text, len(r.Rows))
		}
	}
	// the values arrived
	s.Command(ctx, "lama cepat")
	s.Command(ctx, "jam 15:00 10:30")
	s.Command(ctx, "klik 2")
	s.Command(ctx, "batas 12")
	s.Command(ctx, "pagi mati")
	got := s.Jokes.State(ctx)
	if got.Show != "cepat" || strings.Join(got.Times, ",") != "10:30,15:00" || *got.Click != 2 || *got.Limit != 12 || *got.Morning {
		t.Fatalf("state = %+v", got)
	}
	text := s.Command(ctx, "").Text
	for _, want := range []string{"Lama tampil: cepat (teks 5-11 dtk, gambar 7 dtk)", "Setelah sapaan pagi: mati", "Jam tambahan: 10:30, 15:00", "Klik karakter: 1 dari 2 klik", "Batas per hari: 12", "jam tenang", "tidak menyimpan isi candaan"} {
		if !strings.Contains(text, want) {
			t.Errorf("the settings lack %q:\n%s", want, text)
		}
	}
	for _, k := range st.writes {
		allowed := false
		for _, a := range jokes.Keys {
			allowed = allowed || a == k
		}
		if !allowed {
			t.Fatalf("a write to %q", k)
		}
	}
}

func TestTimingMistakesChangeNothing(t *testing.T) {
	s, st, _ := rig()
	ctx := context.Background()
	for _, args := range []string{
		"lama", "lama kilat", "lama cepat normal", "pagi", "pagi mungkin", "pagi nyala mati", "jam", "jam 24:00", "jam 9:5", "jam 10:00 10:10",
		"jam 09:00 10:00 11:00 12:00", "jam 10:30 10:30", "jam mati 10:30", "klik", "klik -1", "klik 101", "klik banyak", "klik 1 2", "batas", "batas 0",
		"batas 51", "batas x", "acak", "mode teks", "tes 1",
	} {
		before := len(st.writes)
		r := s.Command(ctx, args)
		if len(st.writes) != before {
			t.Errorf("/jokes %s wrote %v", args, st.writes[before:])
		}
		if !strings.Contains(r.Text, "/jokes") && !strings.Contains(r.Text, "Pakai") && !strings.Contains(r.Text, "Contoh") {
			t.Errorf("/jokes %s gave no help: %q", args, r.Text)
		}
		if len(r.Rows) != 0 { // a mistake is an answer, not a new settings screen
			t.Errorf("/jokes %s showed the buttons", args)
		}
	}
	// friendly: an example is given
	if r := s.Command(ctx, "jam 9:5"); !strings.Contains(r.Text, "Contoh: /jokes jam 10:30 15:00") {
		t.Errorf("no example: %q", r.Text)
	}
	if r := s.Command(ctx, "klik 500"); !strings.Contains(r.Text, "0 sampai 100") {
		t.Errorf("no range: %q", r.Text)
	}
}

func TestSpeedButtons(t *testing.T) {
	s, _, _ := rig()
	ctx := context.Background()
	r := s.Command(ctx, "")
	if len(r.Rows) != 3 || len(r.Rows[2]) != 3 || r.Rows[2][0].Text != "🐇 Cepat" || r.Rows[2][1].Text != "• 🙂 Normal" || r.Rows[2][2].Text != "🐢 Lama" {
		t.Fatalf("rows = %+v", r.Rows)
	}
	cb, ok := s.Callback(ctx, "jk:s:lama")
	if !ok || cb.Toast != "Lama tampil: lama" || s.Jokes.State(ctx).Show != "lama" || cb.Rows[2][2].Text != "• 🐢 Lama" {
		t.Fatalf("callback = %+v %v", cb, ok)
	}
	if cb, ok := s.Callback(ctx, "jk:s:kilat"); !ok || !cb.Keep || s.Jokes.State(ctx).Show != "lama" {
		t.Fatalf("a bad speed: %+v %v", cb, ok)
	}
	for _, b := range r.Rows[2] {
		if len(b.Data) > 64 {
			t.Errorf("callback data %q", b.Data)
		}
	}
	// mode buttons still work next to them
	if cb, ok := s.Callback(ctx, "jk:gambar"); !ok || s.Jokes.Mode(ctx) != "gambar" || len(cb.Rows) != 3 {
		t.Fatalf("mode button: %+v", cb)
	}
}

func TestDescribeShowsDefaultsAndWhatWasSet(t *testing.T) {
	d := Describe(jokes.State{Mode: "teks"})
	for _, want := range []string{"Lama tampil: normal (teks 7-15 dtk, gambar 10 dtk) (bawaan)", "Setelah sapaan pagi: nyala (bawaan)", "Jam tambahan: tidak ada", "1 dari 4 klik (bawaan", "Batas per hari: 8 (bawaan"} {
		if !strings.Contains(d, want) {
			t.Errorf("default text lacks %q:\n%s", want, d)
		}
	}
	zero := 0
	d = Describe(jokes.State{Mode: "mati", Click: &zero})
	if !strings.Contains(d, "Klik karakter: tidak ada candaan") {
		t.Errorf("click 0:\n%s", d)
	}
}

func TestTimingFromTheBubble(t *testing.T) {
	s, _, _ := rig()
	ctx := context.Background()
	if got := s.Text(ctx, "klik 3"); !strings.Contains(got, "1 dari 3 klik") {
		t.Errorf("bubble klik = %q", got)
	}
	if got := s.Text(ctx, "klik x"); !strings.Contains(got, "0 sampai 100") || s.Jokes.State(ctx).Click == nil || *s.Jokes.State(ctx).Click != 3 {
		t.Errorf("bubble bad klik = %q", got)
	}
}
