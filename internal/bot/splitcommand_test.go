package bot

import "testing"

func TestSplitCommandEndsAtASpaceOrALineEnd(t *testing.T) {
	for _, tt := range []struct{ in, cmd, args string }{
		{"/solusi", "solusi", ""},
		{"/solusi\nJudul: a b c\nSolusi: x", "solusi", "Judul: a b c\nSolusi: x"},
		{"/solusi\r\nJudul: a", "solusi", "Judul: a"},
		{"/solusi Judul: a", "solusi", "Judul: a"},
		{"/kb@TunasBot ubah 12\nJudul: x", "kb", "ubah 12\nJudul: x"},
		{"/log kemarin\n- a\n- b", "log", "kemarin\n- a\n- b"},
		{"  /Status  ", "status", ""},
		{"/remind +30m minum", "remind", "+30m minum"},
		{"/a\tb", "a", "b"},
	} {
		cmd, args, ok := SplitCommand(tt.in)
		if !ok || cmd != tt.cmd || args != tt.args {
			t.Errorf("SplitCommand(%q) = %q, %q, %v; want %q, %q", tt.in, cmd, args, ok, tt.cmd, tt.args)
		}
	}
	if _, _, ok := SplitCommand("halo"); ok {
		t.Error("text is not a command")
	}
	if _, _, ok := SplitCommand("/"); ok {
		t.Error("a bare slash is not a command")
	}
}
