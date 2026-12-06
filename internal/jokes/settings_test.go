package jokes

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseTimes(t *testing.T) {
	ok := []struct {
		in   []string
		want []string
	}{
		{nil, nil},
		{[]string{}, nil},
		{[]string{"10:30"}, []string{"10:30"}},
		{[]string{"15:00", "10:30"}, []string{"10:30", "15:00"}}, // sorted
		{[]string{"00:00"}, []string{"00:00"}},
		{[]string{"23:59"}, []string{"23:59"}},
		{[]string{"10:00", "10:30"}, []string{"10:00", "10:30"}}, // exactly 30 minutes apart
		{[]string{"09:00", "12:00", "15:00"}, []string{"09:00", "12:00", "15:00"}},
		{[]string{" 10:30 "}, []string{"10:30"}}, // a stray space is trimmed
		{[]string{"00:00", "23:30"}, []string{"00:00", "23:30"}},
	}
	for _, tt := range ok {
		got, err := ParseTimes(tt.in)
		if err != nil || !reflect.DeepEqual(got, tt.want) {
			t.Errorf("ParseTimes(%q) = %v, %v; want %v", tt.in, got, err, tt.want)
		}
	}
	bad := [][]string{
		{"24:00"}, {"25:00"}, {"9:5"}, {"9:30"}, {"09:5"}, {"10:60"}, {"10:30:00"}, {"1030"}, {"10.30"}, {"10-30"}, {""}, {" "},
		{"jam"}, {"10:30pm"}, {"10:30 15:00"}, {"-1:00"}, {"+9:00"}, {"１０:３０"}, {"10:3O"}, {"AB:CD"},
		{"10:30", "10:30"},                   // a duplicate
		{"10:00", "10:29"},                   // 29 minutes apart
		{"10:00", "10:01"},                   // one minute apart
		{"23:50", "00:10"},                   // 20 minutes apart across midnight
		{"09:00", "12:00", "15:00", "18:00"}, // four
		{"09:00", "09:10", "15:00"},          // two of three too close
	}
	for _, in := range bad {
		if got, err := ParseTimes(in); err == nil {
			t.Errorf("ParseTimes(%q) = %v, accepted", in, got)
		}
	}
	// the messages are friendly (Indonesian, with an example for a bad format)
	if _, err := ParseTimes([]string{"9:5"}); err == nil || !strings.Contains(err.Error(), "10:30") {
		t.Errorf("message = %v", err)
	}
}

func TestParseClickAndLimit(t *testing.T) {
	for in, want := range map[string]int{"0": 0, "1": 1, "4": 4, "100": 100, " 7 ": 7, "007": 7} {
		if n, err := ParseClick(in); err != nil || n != want {
			t.Errorf("ParseClick(%q) = %d, %v", in, n, err)
		}
	}
	for _, in := range []string{"", "-1", "101", "1000", "a", "1.5", "4 5", "٣"} {
		if n, err := ParseClick(in); err == nil {
			t.Errorf("ParseClick(%q) = %d, accepted", in, n)
		}
	}
	for in, want := range map[string]int{"1": 1, "8": 8, "50": 50} {
		if n, err := ParseLimit(in); err != nil || n != want {
			t.Errorf("ParseLimit(%q) = %d, %v", in, n, err)
		}
	}
	for _, in := range []string{"", "0", "-3", "51", "x", "2.5"} {
		if n, err := ParseLimit(in); err == nil {
			t.Errorf("ParseLimit(%q) = %d, accepted", in, n)
		}
	}
}

func TestShowDurations(t *testing.T) {
	long := strings.Repeat("a", 200)
	tests := []struct {
		show, text string
		want       time.Duration
	}{
		{"normal", "", 7 * time.Second}, // 5 s, raised to the minimum
		{"normal", "pendek", 7 * time.Second},
		{"normal", strings.Repeat("a", 50), 8500 * time.Millisecond}, // 5 + 3.5
		{"normal", long, 15 * time.Second},
		{"cepat", "", 5 * time.Second},
		{"cepat", strings.Repeat("a", 100), 9900 * time.Millisecond}, // 5 + 100 x 49 ms
		{"cepat", long, 11 * time.Second},
		{"lama", "", 12 * time.Second},
		{"lama", strings.Repeat("a", 100), 17600 * time.Millisecond}, // 5 + 100 x 126 ms, over the minimum 12
		{"lama", long, 27 * time.Second},
		{"", "pendek", 7 * time.Second}, // unknown = normal
		{"naga", long, 15 * time.Second},
		{"normal", "é", 7 * time.Second}, // characters, not bytes
	}
	for _, tt := range tests {
		if got := TextShowFor(tt.text, tt.show); got != tt.want {
			t.Errorf("TextShowFor(%d chars, %q) = %v, want %v", len(tt.text), tt.show, got, tt.want)
		}
	}
	for show, want := range map[string]time.Duration{"cepat": 7 * time.Second, "normal": 10 * time.Second, "lama": 18 * time.Second, "": 10 * time.Second, "x": 10 * time.Second} {
		if got := ImageShowFor(show); got != want {
			t.Errorf("ImageShowFor(%q) = %v", show, got)
		}
	}
	// the three speeds are ordered for any text
	for n := 0; n < 300; n += 10 {
		txt := strings.Repeat("a", n)
		if !(TextShowFor(txt, "cepat") <= TextShowFor(txt, "normal") && TextShowFor(txt, "normal") <= TextShowFor(txt, "lama")) {
			t.Fatalf("speeds out of order at %d characters", n)
		}
	}
}

func TestStateOnlyHasWhatWasSet(t *testing.T) {
	ctx := context.Background()
	s, st, _ := newService("")
	if got := s.State(ctx); got.Mode != "teks" || got.Show != "" || got.Morning != nil || got.Times != nil || got.Click != nil || got.Limit != nil {
		t.Fatalf("nothing set: %+v", got)
	}
	if err := s.SetShow(ctx, "lama"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMorning(ctx, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetTimes(ctx, []string{"15:00", "10:30"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetClick(ctx, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.SetLimit(ctx, 20); err != nil {
		t.Fatal(err)
	}
	got := s.State(ctx)
	if got.Show != "lama" || got.Morning == nil || *got.Morning || !reflect.DeepEqual(got.Times, []string{"10:30", "15:00"}) || got.Click == nil || *got.Click != 0 || got.Limit == nil || *got.Limit != 20 {
		t.Fatalf("state = %+v", got)
	}
	if err := s.SetMorning(ctx, true); err != nil || *s.State(ctx).Morning != true {
		t.Fatal("morning on")
	}
	if err := s.SetTimes(ctx, nil); err != nil || len(s.State(ctx).Times) != 0 {
		t.Fatal("times off")
	}
	// rejected values are not stored
	n := len(st.writes)
	for _, err := range []error{s.SetShow(ctx, "kilat"), s.SetShow(ctx, ""), s.SetClick(ctx, -1), s.SetClick(ctx, 101), s.SetLimit(ctx, 0), s.SetLimit(ctx, 51),
		s.SetTimes(ctx, []string{"24:00"}), s.SetTimes(ctx, []string{"10:00", "10:10"}), s.SetTimes(ctx, []string{"1:00", "2:00", "3:00", "4:00"})} {
		if err == nil {
			t.Error("an invalid value was accepted")
		}
	}
	if len(st.writes) != n {
		t.Fatalf("an invalid value was written: %v", st.writes[n:])
	}
	// the six keys are the only ones ever written, and the mode did not move
	allowed := map[string]bool{}
	for _, k := range Keys {
		allowed[k] = true
	}
	for _, k := range st.writes {
		if !allowed[k] {
			t.Fatalf("a write to %q", k)
		}
	}
	if !reflect.DeepEqual(Keys, []string{"jokes.mode", "jokes.show", "jokes.pagi", "jokes.jam", "jokes.klik", "jokes.batas"}) {
		t.Fatalf("keys = %v", Keys)
	}
}

func TestBrokenStoredValuesCountAsNotSet(t *testing.T) {
	ctx := context.Background()
	s, st, _ := newService("")
	st.values = map[string]any{
		KeyShow: "kilat", KeyMorning: "mungkin", KeyTimes: []string{"25:61"}, KeyClick: 500, KeyLimit: 0,
	}
	got := s.State(ctx)
	if got.Show != "" || got.Morning != nil || got.Times != nil || got.Click != nil || got.Limit != nil {
		t.Fatalf("broken values were used: %+v", got)
	}
	st.values = map[string]any{KeyShow: 5, KeyMorning: 1, KeyTimes: "10:30", KeyClick: "x", KeyLimit: []int{1}} // wrong types
	if got := s.State(ctx); got.Show != "" || got.Morning != nil || got.Times != nil || got.Click != nil || got.Limit != nil {
		t.Fatalf("wrong types were used: %+v", got)
	}
	st.getErr = context.DeadlineExceeded // an unreadable database: the mode falls back, nothing else is claimed
	if got := s.State(ctx); got.Mode != DefaultMode || got.Show != "" || got.Click != nil {
		t.Fatalf("unreadable: %+v", got)
	}
}
