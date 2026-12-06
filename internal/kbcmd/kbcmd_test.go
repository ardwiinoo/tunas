package kbcmd

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/ardwiinoo/tunas/internal/bot"
	"github.com/ardwiinoo/tunas/internal/kb"
	"github.com/ardwiinoo/tunas/internal/store/storetest"
)

const owner = 4242

type rig struct {
	s     *Service
	logs  *bytes.Buffer
	now   time.Time
	drafs *kb.Drafts
}

func newRig(t *testing.T) *rig {
	t.Helper()
	db := storetest.New(t)
	r := &rig{logs: &bytes.Buffer{}, now: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}
	log := slog.New(slog.NewTextHandler(r.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	r.drafs = &kb.Drafts{Now: func() time.Time { return r.now }}
	r.s = &Service{KB: &kb.Service{DB: db, Log: log}, Drafts: r.drafs, Owner: owner, Log: log}
	return r
}

func (r *rig) cmd(t *testing.T, text string) bot.Reply {
	t.Helper()
	cmd, args, ok := bot.SplitCommand(text)
	if !ok {
		t.Fatalf("not a command: %q", text)
	}
	reply, handled := r.s.Command(context.Background(), cmd, args)
	if !handled {
		t.Fatalf("/%s was not handled", cmd)
	}
	return reply
}

func (r *rig) tap(t *testing.T, data string) bot.Reply {
	t.Helper()
	reply, ok := r.s.Callback(context.Background(), data)
	if !ok {
		t.Fatalf("button %q was not handled", data)
	}
	return reply
}

// all returns every message of a reply, in order.
func all(r bot.Reply) []bot.Reply {
	out := []bot.Reply{}
	if r.Text != "" || len(r.Rows) > 0 {
		first := r
		first.Next = nil
		out = append(out, first)
	}
	return append(out, r.Next...)
}

func texts(r bot.Reply) string {
	var parts []string
	for _, m := range all(r) {
		parts = append(parts, m.Text)
	}
	return strings.Join(parts, "\n")
}

func buttons(r bot.Reply) []bot.Button {
	var out []bot.Button
	for _, m := range all(r) {
		for _, row := range m.Rows {
			out = append(out, row...)
		}
	}
	return out
}

func find(bs []bot.Button, contains string) (bot.Button, bool) {
	for _, b := range bs {
		if strings.Contains(b.Text, contains) {
			return b, true
		}
	}
	return bot.Button{}, false
}

const sample = `/solusi
Judul: koneksi Postgres ditolak dari container
Error: dial tcp 10.5.6.7:5432: connect: connection refused
Sebab: aplikasi memanggil localhost
Solusi: pakai host postgres di DATABASE_URL=postgres://u:hunter2@postgres:5432/x
Tag: go, docker
Proyek: tunas`

func TestTheTemplate(t *testing.T) {
	r := newRig(t)
	reply := r.cmd(t, "/solusi")
	if !reply.HTML || !strings.Contains(reply.Text, "<pre>/solusi\nJudul:") || !strings.Contains(reply.Text, "Proyek: tunas") {
		t.Fatalf("template = %q", reply.Text)
	}
	if r.drafs.Len() != 0 {
		t.Fatal("the template made a draft")
	}
	// what is in the template parses (it is the format the command reads)
	body := strings.TrimSuffix(strings.TrimPrefix(reply.Text[strings.Index(reply.Text, "<pre>")+5:], "/solusi\n"), "</pre>")
	if _, err := kb.ParseLabeled(strings.ReplaceAll(body, "&#34;", `"`)); err != nil {
		t.Fatalf("the template does not parse: %v", err)
	}
}

func TestPreviewRedactsAndSaveStoresTheRedactedText(t *testing.T) {
	r := newRig(t)
	reply := r.cmd(t, sample)
	text := texts(reply)
	for _, secret := range []string{"hunter2", "10.5.6.7"} {
		if strings.Contains(text, secret) {
			t.Fatalf("the preview shows %q:\n%s", secret, text)
		}
	}
	for _, want := range []string{"Pratinjau catatan baru", "koneksi Postgres ditolak dari container", "Signature:", "diredaksi:", "string koneksi", "IP", "nama klien", "tunas"} {
		if !strings.Contains(text, want) {
			t.Errorf("the preview lacks %q:\n%s", want, text)
		}
	}
	bs := buttons(reply)
	save, ok := find(bs, "Simpan")
	cancel, ok2 := find(bs, "Batal")
	if !ok || !ok2 || !strings.HasPrefix(save.Data, "kb:s:") || !strings.HasPrefix(cancel.Data, "kb:x:") || len(save.Data) > 64 {
		t.Fatalf("buttons = %+v", bs)
	}
	// nothing is stored until Simpan
	if live, _, _ := r.s.KB.Counts(context.Background()); live != 0 {
		t.Fatal("stored before Simpan")
	}
	saved := r.tap(t, save.Data)
	if !strings.Contains(saved.Text, "#1") || saved.Toast != "Tersimpan" {
		t.Fatalf("saved = %+v", saved)
	}
	e, err := r.s.KB.Get(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(e.Solution, "hunter2") || strings.Contains(e.ErrorExcerpt, "10.5.6.7") || !strings.Contains(e.Solution, "[REDAKSI:dburl]") ||
		!strings.Contains(e.ErrorExcerpt, "[REDAKSI:ip]") || e.Signature != "dial tcp <ip>:<n>: connect: connection refused" {
		t.Fatalf("entry = %+v", e)
	}
	// a second Simpan on the same draft saves nothing more
	again := r.tap(t, save.Data)
	if !again.Keep || !strings.Contains(again.Toast, "kedaluwarsa") {
		t.Fatalf("second Simpan = %+v", again)
	}
	if live, _, _ := r.s.KB.Counts(context.Background()); live != 1 {
		t.Fatalf("%d notes after two taps", live)
	}
}

func TestCancelExpiryAndRestart(t *testing.T) {
	r := newRig(t)
	reply := r.cmd(t, sample)
	save, _ := find(buttons(reply), "Simpan")
	cancel, _ := find(buttons(reply), "Batal")
	if c := r.tap(t, cancel.Data); !strings.Contains(c.Text, "Dibatalkan") {
		t.Fatalf("cancel = %+v", c)
	}
	if got := r.tap(t, save.Data); !got.Keep || !strings.Contains(got.Toast, "kedaluwarsa") {
		t.Fatalf("Simpan after Batal = %+v", got)
	}
	// ten minutes pass
	reply = r.cmd(t, sample)
	save, _ = find(buttons(reply), "Simpan")
	r.now = r.now.Add(kb.DraftTTL)
	if got := r.tap(t, save.Data); !got.Keep || !strings.Contains(got.Toast, "kedaluwarsa") {
		t.Fatalf("Simpan after 10 minutes = %+v", got)
	}
	// the server restarts: the drafts are gone, with a clear message
	reply = r.cmd(t, sample)
	save, _ = find(buttons(reply), "Simpan")
	r.s.Drafts = &kb.Drafts{}
	if got := r.tap(t, save.Data); !got.Keep || !strings.Contains(got.Toast, "Kirim ulang") {
		t.Fatalf("Simpan after a restart = %+v", got)
	}
	if live, _, _ := r.s.KB.Counts(context.Background()); live != 0 {
		t.Fatal("something was stored")
	}
	// another chat can not save the owner's draft (the Drafts check, behind the owner check of the bot)
	r.s.Drafts = r.drafs
	reply = r.cmd(t, sample)
	save, _ = find(buttons(reply), "Simpan")
	id := strings.TrimPrefix(save.Data, "kb:s:")
	if _, err := r.drafs.Take(owner+1, id); err != kb.ErrDraftOwner {
		t.Fatalf("another chat: %v", err)
	}
	// more than 5 drafts: the oldest buttons stop working
	var first string
	for i := 0; i < 7; i++ {
		rep := r.cmd(t, sample)
		sv, _ := find(buttons(rep), "Simpan")
		if i == 0 {
			first = sv.Data
		}
	}
	if got := r.tap(t, first); !got.Keep {
		t.Fatalf("an old draft still worked: %+v", got)
	}
}

func TestBadInputGetsFriendlyHelp(t *testing.T) {
	r := newRig(t)
	for _, in := range []string{
		"/solusi koneksi ditolak saja",
		"/solusi Judul: abc",                           // no Solusi
		"/solusi Solusi: x",                            // no Judul
		"/solusi Judul: ab\nSolusi: x",                 // title too short
		"/solusi Judul: abc\nSolusi: x\nTag: Bad Tag!", // tag
		"/solusi Judul: abc\nJudul: def\nSolusi: x",    // twice
		"/solusi Judul: " + strings.Repeat("x", 130) + "\nSolusi: x",
	} {
		reply := r.cmd(t, in)
		if len(buttons(reply)) != 0 || reply.Text == "" || r.drafs.Len() != 0 {
			t.Errorf("%q: %+v (drafts %d)", in, reply, r.drafs.Len())
		}
	}
	if live, _, _ := r.s.KB.Counts(context.Background()); live != 0 {
		t.Fatal("something was stored")
	}
}

func TestLongNotesAreSplitIntoMessages(t *testing.T) {
	r := newRig(t)
	long := strings.Repeat("a < b && c > d \"quoted\" 'x'\n", 200)
	in := "/solusi\nJudul: catatan panjang sekali\nError: " + strings.Repeat("e", 1400) + "\nSebab: " + strings.Repeat("s", 900) + "\nSolusi: " + long[:3900]
	reply := r.cmd(t, in)
	msgs := all(reply)
	if len(msgs) < 2 {
		t.Fatalf("%d message", len(msgs))
	}
	for i, m := range msgs {
		if utf8.RuneCountInString(m.Text) > 4096 || !m.HTML {
			t.Errorf("message %d has %d characters", i, utf8.RuneCountInString(m.Text))
		}
		if strings.Count(m.Text, "<pre>") != strings.Count(m.Text, "</pre>") || strings.Count(m.Text, "<b>") != strings.Count(m.Text, "</b>") {
			t.Errorf("message %d has unbalanced tags", i)
		}
		if (i == len(msgs)-1) != (len(m.Rows) > 0) {
			t.Errorf("message %d: the buttons belong on the last message only", i)
		}
	}
	// the escaped text is complete
	joined := texts(reply)
	if got := strings.Count(joined, "&amp;&amp;"); got != strings.Count(long[:3900], "&&") {
		t.Errorf("text lost or duplicated in the split: %d", got)
	}
	// saved, then viewed: still split, still complete
	save, _ := find(buttons(reply), "Simpan")
	r.tap(t, save.Data)
	view := r.cmd(t, "/kb 1")
	for i, m := range all(view) {
		if utf8.RuneCountInString(m.Text) > 4096 {
			t.Errorf("view message %d too long", i)
		}
	}
	// a single line of 4000 characters of '&' (6 times longer escaped) is cut safely
	amp := "/solusi\nJudul: ampersand\nSolusi: " + strings.Repeat("&", 3900)
	for i, m := range all(r.cmd(t, amp)) {
		if utf8.RuneCountInString(m.Text) > 4096 {
			t.Errorf("ampersand message %d has %d characters", i, utf8.RuneCountInString(m.Text))
		}
	}
}

func save(t *testing.T, r *rig, text string) {
	t.Helper()
	reply := r.cmd(t, text)
	b, ok := find(buttons(reply), "Simpan")
	if !ok {
		t.Fatalf("no preview for %q: %+v", text, reply)
	}
	r.tap(t, b.Data)
}

func TestSearchViewAndUse(t *testing.T) {
	r := newRig(t)
	save(t, r, sample)
	save(t, r, "/solusi\nJudul: port sudah dipakai\nError: listen tcp :8080: bind: address already in use\nSolusi: hentikan proses lama atau ganti port\nTag: go")
	// a variant of the error with other numbers finds the note
	hit := r.cmd(t, "/kb cari dial tcp 192.168.3.4:5433: connect: connection refused")
	if !strings.Contains(texts(hit), "koneksi Postgres ditolak") || !strings.Contains(texts(hit), "dipakai 0×") {
		t.Fatalf("search = %q", texts(hit))
	}
	if _, ok := find(buttons(hit), "Lihat #1"); !ok {
		t.Fatalf("no view button: %+v", buttons(hit))
	}
	// an unrelated search says so, honestly
	if got := r.cmd(t, "/kb cari resep nasi goreng"); got.Text != "Tidak ada catatan yang cocok." {
		t.Fatalf("unrelated = %q", got.Text)
	}
	if got := r.cmd(t, "/kb cari"); !strings.Contains(got.Text, "Pakai:") {
		t.Fatalf("empty search = %q", got.Text)
	}
	// /cari is the web search and is not ours
	if _, handled := r.s.Command(context.Background(), "cari", "x"); handled {
		t.Fatal("/cari was taken from the web search")
	}
	// the view, with buttons; tapping Lihat sends new messages and keeps the list
	view := r.tap(t, "kb:v:1")
	if !view.Keep || !strings.Contains(texts(view), "Dipakai 0× berhasil, 0× gagal") {
		t.Fatalf("view = %+v", view)
	}
	vb := buttons(view)
	for _, want := range []string{"Berhasil", "Gagal", "Arsipkan", "Hapus"} {
		if _, ok := find(vb, want); !ok {
			t.Errorf("the view has no %s button", want)
		}
	}
	// use: the button and the command
	if got := r.tap(t, "kb:ok:1"); !got.Keep || !strings.Contains(got.Toast, "berhasil (dipakai 1×)") {
		t.Fatalf("ok = %+v", got)
	}
	if got := r.cmd(t, "/berhasil 1"); !strings.Contains(got.Text, "dipakai 2×") {
		t.Fatalf("/berhasil = %q", got.Text)
	}
	if got := r.cmd(t, "/gagal #2"); !strings.Contains(got.Text, "#2 gagal (1×)") {
		t.Fatalf("/gagal = %q", got.Text)
	}
	if got := r.cmd(t, "/berhasil 99"); !strings.Contains(got.Text, "tidak ada") {
		t.Fatalf("missing id = %q", got.Text)
	}
	for _, in := range []string{"/berhasil", "/berhasil abc", "/gagal 0", "/gagal -3"} {
		if got := r.cmd(t, in); !strings.Contains(got.Text, "Pakai:") {
			t.Errorf("%s = %q", in, got.Text)
		}
	}
	stats := r.cmd(t, "/kb")
	if !strings.Contains(stats.Text, "2 aktif, 0 diarsipkan") || len(buttons(stats)) != 2 {
		t.Fatalf("stats = %+v", stats)
	}
}

func TestArchiveRestoreAndDelete(t *testing.T) {
	r := newRig(t)
	save(t, r, sample)
	q := "/kb cari dial tcp 10.9.9.9:1: connection refused"
	if !strings.Contains(texts(r.cmd(t, q)), "#1") {
		t.Fatal("not found")
	}
	if got := r.cmd(t, "/kb arsip 1"); !strings.Contains(got.Text, "diarsipkan") {
		t.Fatalf("archive = %q", got.Text)
	}
	if got := r.cmd(t, q); got.Text != "Tidak ada catatan yang cocok." {
		t.Fatalf("an archived note was found: %q", got.Text)
	}
	if !strings.Contains(texts(r.cmd(t, "/kb 1")), "(diarsipkan)") {
		t.Fatal("the view does not say archived")
	}
	if _, ok := find(buttons(r.cmd(t, "/kb 1")), "Pulihkan"); !ok {
		t.Fatal("no restore button on an archived note")
	}
	if got := r.cmd(t, "/kb pulihkan 1"); !strings.Contains(got.Text, "dipulihkan") {
		t.Fatalf("restore = %q", got.Text)
	}
	if !strings.Contains(texts(r.cmd(t, q)), "#1") {
		t.Fatal("not found after restoring")
	}
	// delete asks first and deletes nothing yet
	ask := r.cmd(t, "/kb hapus 1")
	if !strings.Contains(ask.Text, "permanen") || len(buttons(ask)) != 2 {
		t.Fatalf("ask = %+v", ask)
	}
	if live, _, _ := r.s.KB.Counts(context.Background()); live != 1 {
		t.Fatal("deleted before the confirmation")
	}
	if got := r.tap(t, "kb:dn:1"); !strings.Contains(got.Text, "Dibatalkan") {
		t.Fatalf("no = %+v", got)
	}
	if live, _, _ := r.s.KB.Counts(context.Background()); live != 1 {
		t.Fatal("deleted after Batal")
	}
	if got := r.tap(t, "kb:dy:1"); !strings.Contains(got.Text, "dihapus") {
		t.Fatalf("yes = %+v", got)
	}
	if live, arch, _ := r.s.KB.Counts(context.Background()); live+arch != 0 {
		t.Fatal("not deleted")
	}
	if got := r.tap(t, "kb:dy:1"); !strings.Contains(got.Text, "sudah tidak ada") {
		t.Fatalf("a stale Ya = %+v", got)
	}
	// the buttons of the list of a note that is gone do not break
	if got := r.tap(t, "kb:v:1"); !strings.Contains(texts(got), "tidak ada") && got.Toast == "" && got.Text == "" {
		t.Fatalf("view of a missing note = %+v", got)
	}
}

func TestEdit(t *testing.T) {
	r := newRig(t)
	save(t, r, sample)
	// without labels: the note as a template to copy
	tpl := r.cmd(t, "/kb ubah 1")
	if !strings.Contains(tpl.Text, "/kb ubah 1\nJudul: koneksi Postgres ditolak dari container") || !strings.Contains(tpl.Text, "Tag: go, docker") {
		t.Fatalf("template = %q", tpl.Text)
	}
	// only the labels that are given change, through the same preview
	prev := r.cmd(t, "/kb ubah 1\nSolusi: pakai host postgres; password=baru123\nTag: go")
	text := texts(prev)
	if !strings.Contains(text, "Pratinjau perubahan #1") || strings.Contains(text, "baru123") || !strings.Contains(text, "koneksi Postgres ditolak dari container") {
		t.Fatalf("preview = %q", text)
	}
	b, _ := find(buttons(prev), "Simpan")
	if got := r.tap(t, b.Data); !strings.Contains(got.Text, "diperbarui") {
		t.Fatalf("saved = %+v", got)
	}
	e, _ := r.s.KB.Get(context.Background(), 1)
	if e.Title != "koneksi Postgres ditolak dari container" || !strings.Contains(e.Solution, "[REDAKSI:secret]") || strings.Join(e.Tags, ",") != "go" || e.Project != "tunas" || e.Signature == "" {
		t.Fatalf("entry = %+v", e)
	}
	for _, in := range []string{"/kb ubah", "/kb ubah abc", "/kb ubah 99", "/kb ubah 1\nJudul: ab", "/kb ubah 1\nngawur"} {
		got := r.cmd(t, in)
		if len(buttons(got)) != 0 {
			t.Errorf("%q gave a preview", in)
		}
	}
}

func TestUnknownKBCommandGivesUsage(t *testing.T) {
	r := newRig(t)
	for _, in := range []string{"/kb apa", "/kb 1 2", "/kb arsip", "/kb hapus x"} {
		if got := r.cmd(t, in); !strings.Contains(got.Text, "Pakai") {
			t.Errorf("%q = %q", in, got.Text)
		}
	}
	if !Handles("solusi") || !Handles("kb") || !Handles("berhasil") || !Handles("gagal") || Handles("cari") || Handles("status") {
		t.Fatal("the commands that are ours")
	}
	if _, ok := r.s.Callback(context.Background(), "jk:teks"); ok {
		t.Fatal("a joke button was taken")
	}
	if got, ok := r.s.Callback(context.Background(), "kb:zz:1"); !ok || !got.Keep {
		t.Fatalf("an unknown op: %+v", got)
	}
	if got, ok := r.s.Callback(context.Background(), "kb:v:abc"); !ok || !got.Keep {
		t.Fatalf("a bad id: %+v", got)
	}
	if got, ok := r.s.Callback(context.Background(), "kb:v"); !ok || !got.Keep {
		t.Fatalf("no id: %+v", got)
	}
}

func TestTheLogHasNoContent(t *testing.T) {
	r := newRig(t)
	const secret = "rahasia-unik-xyzzy-jangan-dicatat"
	in := "/solusi\nJudul: judul " + secret + "\nError: err " + secret + "\nSolusi: sol " + secret + "\nTag: tagrahasia"
	reply := r.cmd(t, in)
	b, _ := find(buttons(reply), "Simpan")
	r.tap(t, b.Data)
	r.cmd(t, "/kb cari "+secret)
	r.cmd(t, "/kb 1")
	r.cmd(t, "/kb ubah 1\nSolusi: "+secret+" baru")
	r.cmd(t, "/berhasil 1")
	r.tap(t, "kb:ar:1")
	out := r.logs.String()
	for _, bad := range []string{secret, "tagrahasia"} {
		if strings.Contains(out, bad) {
			t.Fatalf("the log contains %q:\n%s", bad, out)
		}
	}
}
