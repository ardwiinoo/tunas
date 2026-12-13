package music

import (
	"bufio"
	"bytes"
	"strings"
	"testing"
)

func TestWebSocketFramesRoundTrip(t *testing.T) {
	for _, n := range []int{5, 200, 70000} {
		msg := bytes.Repeat([]byte("a"), n)
		for _, mask := range []bool{false, true} {
			var b bytes.Buffer
			if err := writeFrame(&b, msg, mask); err != nil {
				t.Fatal(err)
			}
			got, err := readMessage(bufio.NewReader(&b))
			if err != nil || !bytes.Equal(got, msg) {
				t.Fatalf("n=%d mask=%v: %v len=%d", n, mask, err, len(got))
			}
		}
	}
}

// A frame line holds numbers and enums only: a title or an address in a field does not get through.
func TestFrameLineHasNoFreeText(t *testing.T) {
	l := frameLine("iframe", []map[string]any{{"tag": "audio", "paused": false, "vol": 100.0, "ready": 4.0, "src": "https://x/Lagu Rahasia"}},
		[]map[string]any{{"statuses": "usable,Judul Lagu"}}, []map[string]any{{"state": "running"}})
	if strings.Contains(l, "Rahasia") || strings.Contains(l, "https") || strings.Contains(l, "Judul") {
		t.Fatal(l)
	}
	if !strings.Contains(l, "media=1 eme_sessions=1 audio_contexts=1") || !strings.Contains(l, "ctx0=running") {
		t.Fatal(l)
	}
}
