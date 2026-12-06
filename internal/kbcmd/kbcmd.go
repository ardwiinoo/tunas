// Package kbcmd is the Telegram side of the knowledge base (PRD Fase 17a):
// /solusi, /kb, /berhasil and /gagal, with the preview of a note before it is saved.
// Only the owner reaches it (the bot checks that before any handler). It never writes
// the text of a note or of a search to a log.
package kbcmd

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/ardwiinoo/tunas/internal/bot"
	"github.com/ardwiinoo/tunas/internal/kb"
)

// Callback data (at most 64 bytes): "kb:<op>:<id>".
const prefix = "kb:"

// Message limit of Telegram, and how much escaped text one message gets.
const (
	telegramMax = 4096
	chunkMax    = 3500
)

// Service is /solusi, /kb, /berhasil and /gagal.
type Service struct {
	KB     *kb.Service
	Drafts *kb.Drafts
	Owner  int64 // the owner's chat: only it may save a draft
	Log    *slog.Logger
}

const usage = "Pakai:\n" +
	"/solusi — templat catatan (salin, isi, kirim)\n" +
	"/kb — statistik; /kb <id> — lihat catatan\n" +
	"/kb cari <teks> — cari catatan (/cari tetap cari di web)\n" +
	"/kb ubah <id> — ubah catatan; /kb arsip <id>; /kb pulihkan <id>; /kb hapus <id>\n" +
	"/berhasil <id> dan /gagal <id> — catat apakah solusinya manjur"

// Handles reports whether cmd is one of this package's commands.
func Handles(cmd string) bool {
	switch cmd {
	case "solusi", "kb", "berhasil", "gagal":
		return true
	}
	return false
}

// Command runs a command. ok is false for a command that is not ours.
func (s *Service) Command(ctx context.Context, cmd, args string) (bot.Reply, bool) {
	switch cmd {
	case "solusi":
		return s.solusi(ctx, args), true
	case "kb":
		return s.kbCommand(ctx, args), true
	case "berhasil", "gagal":
		return s.mark(ctx, cmd == "berhasil", args), true
	}
	return bot.Reply{}, false
}

func esc(s string) string { return html.EscapeString(s) }

func plain(text string) bot.Reply { return bot.Reply{Text: text} }

// fail logs the class of a failure (never its text, which may quote a note) and
// gives the owner the usual apology.
func (s *Service) fail(op string, err error) bot.Reply {
	if s.Log != nil {
		code := "other"
		var pg *pgconn.PgError
		if errors.As(err, &pg) {
			code = pg.Code
		}
		s.Log.Error("kb command failed", "op", op, "code", code)
	}
	return plain("Maaf, ada gangguan di server. Coba lagi sebentar.")
}

// ---- save with a preview ----

func (s *Service) solusi(ctx context.Context, args string) bot.Reply {
	if strings.TrimSpace(args) == "" {
		return bot.Reply{HTML: true, Text: "Salin templat ini, isi, lalu kirim. <b>Judul</b> dan <b>Solusi</b> wajib; <b>Error</b> sangat dianjurkan (bahan pencarian). Tempelkan baris kunci errornya saja, bukan log mentah.\n\n<pre>/solusi\n" + esc(kb.TemplateText) + "</pre>"}
	}
	l, err := kb.ParseLabeled(args)
	if err != nil {
		return plain("Isiannya belum bisa dibaca: " + err.Error() + ".\nKirim /solusi untuk melihat templatnya.")
	}
	return s.preview(ctx, 0, l.Content())
}

// preview redacts an entry, checks it and shows it with the Simpan / Batal buttons.
// edit is the id of the entry being changed (0 for a new one).
func (s *Service) preview(ctx context.Context, edit int64, c kb.Content) bot.Reply {
	rc, sum := kb.RedactFields(kb.Fields{Title: c.Title, Error: c.Error, Cause: c.Cause, Solution: c.Solution, Project: c.Project, Tags: c.Tags})
	checked, err := (kb.Content{Title: rc.Title, Error: rc.Error, Cause: rc.Cause, Solution: rc.Solution, Project: rc.Project, Tags: rc.Tags}).Check()
	if err != nil {
		return plain("Belum bisa disimpan: " + err.Error() + ".")
	}
	id := s.Drafts.Put(kb.Draft{Owner: s.Owner, Edit: edit, Content: checked, Summary: sum})
	head := "<b>Pratinjau catatan baru</b>"
	if edit != 0 {
		head = fmt.Sprintf("<b>Pratinjau perubahan #%d</b>", edit)
	}
	var sections []string
	sections = append(sections, head)
	sections = append(sections, "<b>Judul:</b> "+esc(checked.Title))
	if sig := kb.Signature(checked.Error); sig != "" {
		sections = append(sections, "<b>Signature:</b> <code>"+esc(sig)+"</code>")
	}
	sections = append(sections, field("Error", checked.Error)...)
	sections = append(sections, field("Sebab", checked.Cause)...)
	sections = append(sections, field("Solusi", checked.Solution)...)
	if len(checked.Tags) > 0 {
		sections = append(sections, "<b>Tag:</b> "+esc(strings.Join(checked.Tags, ", ")))
	}
	if checked.Project != "" {
		sections = append(sections, "<b>Proyek:</b> "+esc(checked.Project))
	}
	if sum.Total() > 0 {
		sections = append(sections, "🔒 <b>diredaksi:</b> "+esc(sum.String()))
	} else {
		sections = append(sections, "🔒 tidak ada rahasia yang terdeteksi")
	}
	sections = append(sections, "Periksa dulu: nama klien atau proyek kantor tidak bisa dideteksi otomatis.")
	rows := [][]bot.Button{{
		{Text: "💾 Simpan", Data: prefix + "s:" + id},
		{Text: "✖ Batal", Data: prefix + "x:" + id},
	}}
	return pack(sections, rows)
}

// field renders a text column as a heading and a <pre> block, in as many pieces as
// the message size needs (empty columns are left out).
func field(name, text string) []string {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	chunks := chunkEscaped(text, chunkMax-200)
	out := make([]string, 0, len(chunks))
	for i, c := range chunks {
		label := "<b>" + name + ":</b>\n"
		if i > 0 {
			label = "<b>" + name + " (lanjutan):</b>\n"
		}
		out = append(out, label+"<pre>"+c+"</pre>")
	}
	return out
}

// chunkEscaped cuts text so that each piece is at most max characters AFTER escaping
// for HTML (cut at line ends where it can).
func chunkEscaped(text string, max int) []string {
	var out []string
	var cur strings.Builder
	curLen := 0
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
			curLen = 0
		}
	}
	for _, line := range strings.SplitAfter(text, "\n") {
		for _, part := range splitRunes(line, max) {
			e := esc(part)
			if curLen+len(e) > max {
				flush()
			}
			cur.WriteString(e)
			curLen += len(e)
		}
	}
	flush()
	return out
}

// splitRunes cuts a line that alone is too long (the escaped form is at most 6 times longer).
func splitRunes(s string, max int) []string {
	step := max / 6
	if step < 1 {
		step = 1
	}
	if len(esc(s)) <= max {
		return []string{s}
	}
	var out []string
	r := []rune(s)
	for len(r) > 0 {
		n := min(step, len(r))
		out = append(out, string(r[:n]))
		r = r[n:]
	}
	return out
}

// pack joins sections into messages of at most chunkMax characters; the buttons go
// on the last message, so that the owner has read everything when they appear.
func pack(sections []string, rows [][]bot.Button) bot.Reply {
	var msgs []string
	var cur strings.Builder
	for _, sec := range sections {
		if cur.Len() > 0 && cur.Len()+1+len(sec) > chunkMax {
			msgs = append(msgs, cur.String())
			cur.Reset()
		}
		if cur.Len() > 0 {
			cur.WriteString("\n")
		}
		cur.WriteString(sec)
	}
	if cur.Len() > 0 {
		msgs = append(msgs, cur.String())
	}
	if len(msgs) == 0 {
		msgs = []string{""}
	}
	replies := make([]bot.Reply, len(msgs))
	for i, m := range msgs {
		replies[i] = bot.Reply{Text: m, HTML: true}
	}
	replies[len(replies)-1].Rows = rows
	first := replies[0]
	first.Next = replies[1:]
	return first
}

// ---- /kb ----

func (s *Service) kbCommand(ctx context.Context, args string) bot.Reply {
	f := strings.Fields(args)
	if len(f) == 0 {
		return s.stats(ctx)
	}
	switch strings.ToLower(f[0]) {
	case "cari":
		_, q, _ := strings.Cut(strings.TrimSpace(args), f[0])
		return s.search(ctx, strings.TrimSpace(q))
	case "ubah":
		return s.edit(ctx, args)
	case "arsip", "pulihkan", "hapus":
		id, ok := idArg(f[1:])
		if !ok {
			return plain("Pakai: /kb " + strings.ToLower(f[0]) + " <id>")
		}
		return s.lifecycle(ctx, strings.ToLower(f[0]), id)
	}
	if id, ok := idArg(f[:1]); ok && len(f) == 1 {
		return s.view(ctx, id)
	}
	return plain(usage)
}

func idArg(f []string) (int64, bool) {
	if len(f) != 1 {
		return 0, false
	}
	id, err := strconv.ParseInt(strings.TrimPrefix(f[0], "#"), 10, 64)
	return id, err == nil && id > 0
}

func (s *Service) stats(ctx context.Context) bot.Reply {
	live, archived, err := s.KB.Counts(ctx)
	if err != nil {
		return s.fail("counts", err)
	}
	recent, err := s.KB.Recent(ctx, 5)
	if err != nil {
		return s.fail("recent", err)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<b>Catatan solusi:</b> %d aktif, %d diarsipkan (batas %d)\n", live, archived, kb.EntriesMax)
	var rows [][]bot.Button
	if len(recent) == 0 {
		b.WriteString("\nBelum ada. Kirim /solusi untuk menyimpan yang pertama.")
	} else {
		b.WriteString("\n<b>Terbaru:</b>\n")
		for _, e := range recent {
			fmt.Fprintf(&b, "<b>#%d</b> %s\n", e.ID, esc(e.Title))
			rows = append(rows, []bot.Button{{Text: fmt.Sprintf("Lihat #%d", e.ID), Data: fmt.Sprintf("%sv:%d", prefix, e.ID)}})
		}
	}
	b.WriteString("\n/kb cari <teks> untuk mencari; /solusi untuk menyimpan.")
	return bot.Reply{HTML: true, Text: b.String(), Rows: rows}
}

// search answers /kb cari <teks>. The text is never stored or logged.
func (s *Service) search(ctx context.Context, q string) bot.Reply {
	if q == "" {
		return plain("Pakai: /kb cari <teks atau potongan error>")
	}
	hits, err := s.KB.Search(ctx, q)
	if err != nil {
		return s.fail("search", err)
	}
	if len(hits) == 0 {
		return plain("Tidak ada catatan yang cocok.")
	}
	var sections []string
	var rows [][]bot.Button
	for _, h := range hits {
		e := h.Entry
		sections = append(sections, fmt.Sprintf("<b>#%d</b> %s\n<i>%s</i>\ndipakai %d×", e.ID, esc(e.Title), esc(excerpt(e.Solution, 200)), e.Uses))
		rows = append(rows, []bot.Button{{Text: fmt.Sprintf("Lihat #%d", e.ID), Data: fmt.Sprintf("%sv:%d", prefix, e.ID)}})
	}
	return pack(sections, rows)
}

func excerpt(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimSpace(string([]rune(s)[:n])) + "…"
}

// entryView renders a whole note, with the buttons of what can be done to it.
func entryView(e kb.Entry) bot.Reply {
	state := ""
	if e.Archived {
		state = " (diarsipkan)"
	}
	sections := []string{fmt.Sprintf("<b>#%d</b> %s%s", e.ID, esc(e.Title), state)}
	if e.Signature != "" {
		sections = append(sections, "<b>Signature:</b> <code>"+esc(e.Signature)+"</code>")
	}
	sections = append(sections, field("Error", e.ErrorExcerpt)...)
	sections = append(sections, field("Sebab", e.Cause)...)
	sections = append(sections, field("Solusi", e.Solution)...)
	if len(e.Tags) > 0 {
		sections = append(sections, "<b>Tag:</b> "+esc(strings.Join(e.Tags, ", ")))
	}
	if e.Project != "" {
		sections = append(sections, "<b>Proyek:</b> "+esc(e.Project))
	}
	sections = append(sections, fmt.Sprintf("Dipakai %d× berhasil, %d× gagal", e.Uses, e.Fails))
	id := e.ID
	archive := []bot.Button{{Text: "📦 Arsipkan", Data: fmt.Sprintf("%sar:%d", prefix, id)}}
	if e.Archived {
		archive = []bot.Button{{Text: "♻️ Pulihkan", Data: fmt.Sprintf("%spu:%d", prefix, id)}}
	}
	return pack(sections, [][]bot.Button{
		{{Text: "👍 Berhasil", Data: fmt.Sprintf("%sok:%d", prefix, id)}, {Text: "👎 Gagal", Data: fmt.Sprintf("%sno:%d", prefix, id)}},
		append(archive, bot.Button{Text: "🗑 Hapus", Data: fmt.Sprintf("%sdel:%d", prefix, id)}),
	})
}

func (s *Service) view(ctx context.Context, id int64) bot.Reply {
	e, err := s.KB.Get(ctx, id)
	if errors.Is(err, kb.ErrNotFound) {
		return plain(fmt.Sprintf("Catatan #%d tidak ada.", id))
	}
	if err != nil {
		return s.fail("get", err)
	}
	return entryView(e)
}

func (s *Service) mark(ctx context.Context, ok bool, args string) bot.Reply {
	id, valid := idArg(strings.Fields(args))
	if !valid {
		cmd := "gagal"
		if ok {
			cmd = "berhasil"
		}
		return plain("Pakai: /" + cmd + " <id>")
	}
	e, err := s.KB.Mark(ctx, id, ok)
	if errors.Is(err, kb.ErrNotFound) {
		return plain(fmt.Sprintf("Catatan #%d tidak ada.", id))
	}
	if err != nil {
		return s.fail("mark", err)
	}
	return plain(markText(ok, e))
}

func markText(ok bool, e kb.Entry) string {
	if ok {
		return fmt.Sprintf("Dicatat: #%d berhasil (dipakai %d×).", e.ID, e.Uses)
	}
	return fmt.Sprintf("Dicatat: #%d gagal (%d×).", e.ID, e.Fails)
}

// edit is /kb ubah <id> [labels]: without labels it gives the note in the template to
// copy; with labels only those that were given change (through the same preview).
func (s *Service) edit(ctx context.Context, args string) bot.Reply {
	rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(args), strings.Fields(args)[0]))
	idTok, labels := rest, ""
	if i := strings.IndexAny(rest, " \t\r\n"); i >= 0 {
		idTok, labels = rest[:i], strings.TrimSpace(rest[i+1:])
	}
	id, ok := idArg([]string{idTok})
	if !ok {
		return plain("Pakai: /kb ubah <id> lalu isian berlabel (hanya yang diisi yang berubah)")
	}
	e, err := s.KB.Get(ctx, id)
	if errors.Is(err, kb.ErrNotFound) {
		return plain(fmt.Sprintf("Catatan #%d tidak ada.", id))
	}
	if err != nil {
		return s.fail("get", err)
	}
	if labels == "" {
		return bot.Reply{HTML: true, Text: fmt.Sprintf("Salin, ubah yang perlu, lalu kirim:\n\n<pre>/kb ubah %d\n%s</pre>", id, esc(template(e)))}
	}
	l, err := kb.ParseLabeled(labels)
	if err != nil {
		return plain("Isiannya belum bisa dibaca: " + err.Error() + ".")
	}
	return s.preview(ctx, id, l.Merge(e.Content()))
}

// template writes a note as labelled lines.
func template(e kb.Entry) string {
	var b strings.Builder
	b.WriteString("Judul: " + e.Title)
	if e.ErrorExcerpt != "" {
		b.WriteString("\nError: " + e.ErrorExcerpt)
	}
	if e.Cause != "" {
		b.WriteString("\nSebab: " + e.Cause)
	}
	b.WriteString("\nSolusi: " + e.Solution)
	if len(e.Tags) > 0 {
		b.WriteString("\nTag: " + strings.Join(e.Tags, ", "))
	}
	if e.Project != "" {
		b.WriteString("\nProyek: " + e.Project)
	}
	return b.String()
}

func (s *Service) lifecycle(ctx context.Context, op string, id int64) bot.Reply {
	switch op {
	case "arsip", "pulihkan":
		e, err := s.KB.SetArchived(ctx, id, op == "arsip")
		if errors.Is(err, kb.ErrNotFound) {
			return plain(fmt.Sprintf("Catatan #%d tidak ada.", id))
		}
		if err != nil {
			return s.fail(op, err)
		}
		if op == "arsip" {
			return plain(fmt.Sprintf("#%d diarsipkan (tidak muncul di pencarian). /kb pulihkan %d untuk mengembalikan.", e.ID, e.ID))
		}
		return plain(fmt.Sprintf("#%d dipulihkan.", e.ID))
	}
	// hapus: ask first
	e, err := s.KB.Get(ctx, id)
	if errors.Is(err, kb.ErrNotFound) {
		return plain(fmt.Sprintf("Catatan #%d tidak ada.", id))
	}
	if err != nil {
		return s.fail("get", err)
	}
	return deleteAsk(e)
}

func deleteAsk(e kb.Entry) bot.Reply {
	return bot.Reply{HTML: true, Text: fmt.Sprintf("Hapus <b>#%d</b> %s secara permanen? Ini tidak bisa dibatalkan (mengarsipkan bisa).", e.ID, esc(e.Title)),
		Rows: [][]bot.Button{{
			{Text: "🗑 Ya, hapus", Data: fmt.Sprintf("%sdy:%d", prefix, e.ID)},
			{Text: "✖ Batal", Data: fmt.Sprintf("%sdn:%d", prefix, e.ID)},
		}}}
}

// ---- buttons ----

// Callback handles the buttons (ok is false for data that is not ours).
func (s *Service) Callback(ctx context.Context, data string) (bot.Reply, bool) {
	rest, ok := strings.CutPrefix(data, prefix)
	if !ok {
		return bot.Reply{}, false
	}
	op, arg, ok := strings.Cut(rest, ":")
	if !ok {
		return bot.Reply{Toast: "Tombol tidak dikenal.", Keep: true}, true
	}
	switch op {
	case "s":
		return s.saveDraft(ctx, arg), true
	case "x":
		if s.Drafts.Discard(s.Owner, arg) {
			return bot.Reply{Text: "Dibatalkan. Tidak ada yang disimpan.", Toast: "Dibatalkan"}, true
		}
		return bot.Reply{Text: "Draf ini sudah tidak ada.", Toast: "Sudah tidak ada"}, true
	}
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil || id <= 0 {
		return bot.Reply{Toast: "Tombol tidak dikenal.", Keep: true}, true
	}
	switch op {
	case "v":
		r := s.view(ctx, id)
		r.Keep = true
		if len(r.Next) > 0 || r.Text != "" { // a view is new messages, the list stays as it was
			r.Next = append([]bot.Reply{{Text: r.Text, HTML: r.HTML, Rows: r.Rows, Next: nil}}, r.Next...)
			r.Text, r.Rows, r.HTML = "", nil, false
		}
		return r, true
	case "ok", "no":
		e, err := s.KB.Mark(ctx, id, op == "ok")
		if errors.Is(err, kb.ErrNotFound) {
			return bot.Reply{Toast: "Catatan sudah tidak ada.", Keep: true}, true
		}
		if err != nil {
			s.fail("mark", err)
			return bot.Reply{Toast: "Gagal.", Keep: true}, true
		}
		return bot.Reply{Toast: markText(op == "ok", e), Keep: true}, true
	case "ar", "pu":
		e, err := s.KB.SetArchived(ctx, id, op == "ar")
		if errors.Is(err, kb.ErrNotFound) {
			return bot.Reply{Toast: "Catatan sudah tidak ada.", Keep: true}, true
		}
		if err != nil {
			s.fail("archive", err)
			return bot.Reply{Toast: "Gagal.", Keep: true}, true
		}
		if op == "ar" {
			return bot.Reply{Toast: fmt.Sprintf("#%d diarsipkan", e.ID), Keep: true}, true
		}
		return bot.Reply{Toast: fmt.Sprintf("#%d dipulihkan", e.ID), Keep: true}, true
	case "del":
		e, err := s.KB.Get(ctx, id)
		if err != nil {
			return bot.Reply{Toast: "Catatan sudah tidak ada.", Keep: true}, true
		}
		r := deleteAsk(e)
		r.Keep = true
		r.Next = []bot.Reply{{Text: r.Text, HTML: true, Rows: r.Rows}}
		r.Text, r.Rows, r.HTML = "", nil, false
		return r, true
	case "dy":
		if err := s.KB.Delete(ctx, id); errors.Is(err, kb.ErrNotFound) {
			return bot.Reply{Text: "Catatan itu sudah tidak ada.", Toast: "Sudah tidak ada"}, true
		} else if err != nil {
			s.fail("delete", err)
			return bot.Reply{Toast: "Gagal.", Keep: true}, true
		}
		return bot.Reply{Text: fmt.Sprintf("#%d dihapus.", id), Toast: "Dihapus"}, true
	case "dn":
		return bot.Reply{Text: "Dibatalkan. Catatan tetap ada.", Toast: "Dibatalkan"}, true
	}
	return bot.Reply{Toast: "Tombol tidak dikenal.", Keep: true}, true
}

func (s *Service) saveDraft(ctx context.Context, id string) bot.Reply {
	d, err := s.Drafts.Take(s.Owner, id)
	if err != nil {
		return bot.Reply{Toast: "Draf kedaluwarsa atau hilang. Kirim ulang isiannya.", Keep: true}
	}
	var e kb.Entry
	if d.Edit == 0 {
		e, err = s.KB.Create(ctx, d.Content)
	} else {
		e, err = s.KB.Update(ctx, d.Edit, d.Content)
	}
	switch {
	case errors.Is(err, kb.ErrFull):
		return bot.Reply{Text: err.Error() + ".", Toast: "Penuh"}
	case errors.Is(err, kb.ErrNotFound):
		return bot.Reply{Text: "Catatan yang diubah sudah tidak ada.", Toast: "Tidak ada"}
	case err != nil:
		s.fail("save", err)
		return bot.Reply{Toast: "Gagal menyimpan.", Keep: true}
	}
	verb := "disimpan"
	if d.Edit != 0 {
		verb = "diperbarui"
	}
	return bot.Reply{HTML: true, Text: fmt.Sprintf("✅ Catatan <b>#%d</b> %s: %s", e.ID, verb, esc(e.Title)), Toast: "Tersimpan",
		Rows: [][]bot.Button{{{Text: fmt.Sprintf("Lihat #%d", e.ID), Data: fmt.Sprintf("%sv:%d", prefix, e.ID)}}}}
}
