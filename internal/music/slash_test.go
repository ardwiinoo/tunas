package music

import (
	"strings"
	"testing"
)

func TestParseSlashTable(t *testing.T) {
	for _, tc := range []struct {
		name, args string
		kind       Kind
		n          int
		text       string
	}{
		{"play", "kopi senja", KPlayText, 0, "kopi senja"},
		{"play", "  Kopi   Senja ", KPlayText, 0, "Kopi Senja"},
		{"play", "2", KPlay, 2, ""},
		{"play", "1", KPlay, 1, ""},
		{"play", "5", KPlay, 5, ""},
		{"play", "0", KUsage, 0, "Nomor hasil harus 1 sampai 5."},
		{"play", "6", KUsage, 0, "Nomor hasil harus 1 sampai 5."},
		{"play", "-1", KUsage, 0, "Nomor hasil harus 1 sampai 5."},
		{"play", "", KUsage, 0, "Pakai: /play"},
		{"play", "https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC?si=abc", KPlay, 0, "spotify:track:4uLU6hMCjMI75M1A2tKUQC"},
		{"play", "https://open.spotify.com/intl-id/track/4uLU6hMCjMI75M1A2tKUQC", KPlay, 0, "spotify:track:4uLU6hMCjMI75M1A2tKUQC"},
		{"play", "spotify:track:4uLU6hMCjMI75M1A2tKUQC", KPlay, 0, "spotify:track:4uLU6hMCjMI75M1A2tKUQC"},
		{"play", "https://open.spotify.com/album/4uLU6hMCjMI75M1A2tKUQC", KUsage, 0, "Baru lagu"},
		{"play", "https://example.com/track/4uLU6hMCjMI75M1A2tKUQC", KPlayText, 0, "https://example.com/track/4uLU6hMCjMI75M1A2tKUQC"},
		{"PLAY", "x y z", KPlayText, 0, "x y z"},
		{"search", "jazz", KSearch, 0, "jazz"},
		{"search", "", KUsage, 0, "Pakai: /search"},
		{"add", "jazz malam", KAdd, 0, "jazz malam"},
		{"add", "3", KQueue, 3, ""},
		{"add", "9", KUsage, 0, "Nomor hasil"},
		{"add", "", KUsage, 0, "Pakai: /add"},
		{"queue", "", KQueueView, 0, ""},
		{"np", "", KNow, 0, ""},
		{"nowplaying", "", KNow, 0, ""},
		{"pause", "", KPause, 0, ""},
		{"resume", "", KResume, 0, ""},
		{"skip", "", KNext, 0, ""},
		{"next", "", KNext, 0, ""},
		{"prev", "", KPrev, 0, ""},
		{"previous", "", KPrev, 0, ""},
		{"volume", "", KVolumeShow, 0, ""},
		{"volume", "0", KVolume, 0, ""},
		{"volume", "100", KVolume, 100, ""},
		{"volume", "40%", KVolume, 40, ""},
		{"volume", "101", KUsage, 0, "Volume harus"},
		{"volume", "-1", KUsage, 0, "Volume harus"},
		{"volume", "keras", KUsage, 0, "Volume harus"},
		{"shuffle", "", KShuffle, -1, ""},
		{"shuffle", "ON", KShuffle, 1, ""},
		{"shuffle", "off", KShuffle, 0, ""},
		{"shuffle", "sering", KUsage, 0, "Pakai: /shuffle"},
		{"repeat", "track", KRepeat, 0, "track"},
		{"repeat", "Context", KRepeat, 0, "context"},
		{"repeat", "off", KRepeat, 0, "off"},
		{"repeat", "", KUsage, 0, "Pakai: /repeat"},
		{"repeat", "all", KUsage, 0, "Pakai: /repeat"},
		{"connect", "", KConnect, 0, ""},
		{"disconnect", "", KDisconnect, 0, ""},
		// /musik keeps the commands of 22b
		{"musik", "", KPanel, 0, ""},
		{"music", "", KPanel, 0, ""},
		{"musik", "jeda", KPause, 0, ""},
		{"musik", "antre 2", KQueue, 2, ""},
		{"musik", "putar 3", KPlay, 3, ""},
		{"musik", "volume 40", KVolume, 40, ""},
		{"musik", "tutup", KClose, 0, ""},
	} {
		c := ParseSlash(tc.name, tc.args)
		if c.Kind != tc.kind || c.N != tc.n && tc.kind != KUsage || !strings.HasPrefix(c.Text, tc.text) && !(tc.kind == KPlayText && c.Text == tc.text) {
			t.Errorf("/%s %q = %+v, want kind %d n %d text %q", tc.name, tc.args, c, tc.kind, tc.n, tc.text)
		}
		if tc.kind == KPlayText && c.Text != tc.text {
			t.Errorf("/%s %q text %q, want %q", tc.name, tc.args, c.Text, tc.text)
		}
	}
}

func TestSlashNamesAreKnownAndUnique(t *testing.T) {
	seen := map[string]bool{}
	for _, n := range SlashNames {
		if seen[n] {
			t.Errorf("duplicate %q", n)
		}
		seen[n] = true
		if n != strings.ToLower(n) || n == "" {
			t.Errorf("name %q", n)
		}
		if c := ParseSlash(n, ""); c.Kind == KUsage && c.Text == Help {
			t.Errorf("%q is listed but not parsed", n)
		}
	}
	if !IsSlash("play") || IsSlash("status") {
		t.Fatal("IsSlash")
	}
}

func TestSpotifyURI(t *testing.T) {
	for in, want := range map[string]string{
		"https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC":          "spotify:track:4uLU6hMCjMI75M1A2tKUQC",
		"https://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC#frag":     "spotify:track:4uLU6hMCjMI75M1A2tKUQC",
		"http://open.spotify.com/track/4uLU6hMCjMI75M1A2tKUQC":           "",
		"https://open.spotify.com.evil.com/track/4uLU6hMCjMI75M1A2tKUQC": "",
		"https://open.spotify.com/track/short":                           "",
		"spotify:track:4uLU6hMCjMI75M1A2tKUQC":                           "spotify:track:4uLU6hMCjMI75M1A2tKUQC",
	} {
		got, _, ok := SpotifyURI(in)
		if (want == "") == ok || got != want && want != "" {
			t.Errorf("%q → %q %v", in, got, ok)
		}
	}
}
