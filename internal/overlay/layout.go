// Package overlay draws Tunas on screen. This file holds the pure,
// platform-independent logic (text wrapping, bubble geometry, window
// placement, show/hide decisions) so it can be tested anywhere; the
// Ebitengine/Win32 parts are in *_windows.go.
package overlay

import (
	"strings"
	"unicode/utf8"
)

// Rect is an axis-aligned rectangle in window (logical) pixels.
type Rect struct{ X, Y, W, H float64 }

// Contains reports whether (px, py) lies inside r.
func (r Rect) Contains(px, py float64) bool {
	return px >= r.X && px < r.X+r.W && py >= r.Y && py < r.Y+r.H
}

// Wrap breaks text into lines no wider than maxW according to measure.
// Words longer than maxW are split by runes. Explicit newlines are kept.
func Wrap(text string, maxW float64, measure func(string) float64) []string {
	var lines []string
	for _, para := range strings.Split(text, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			lines = append(lines, "")
			continue
		}
		cur := ""
		for _, w := range words {
			for measure(w) > maxW && utf8.RuneCountInString(w) > 1 {
				// split an over-long word
				head, tail := splitToFit(w, maxW, measure)
				if cur != "" {
					lines = append(lines, cur)
					cur = ""
				}
				lines = append(lines, head)
				w = tail
			}
			cand := w
			if cur != "" {
				cand = cur + " " + w
			}
			if cur != "" && measure(cand) > maxW {
				lines = append(lines, cur)
				cur = w
			} else {
				cur = cand
			}
		}
		lines = append(lines, cur)
	}
	return lines
}

func splitToFit(w string, maxW float64, measure func(string) float64) (string, string) {
	rs := []rune(w)
	n := 1
	for n < len(rs) && measure(string(rs[:n+1])) <= maxW {
		n++
	}
	return string(rs[:n]), string(rs[n:])
}

// Layout constants (logical pixels at scale 1).
const (
	WindowW      = 340
	WindowH      = 300
	CharW        = 88 // body ellipse ≈ 88×76 plus leaf
	CharH        = 110
	BubbleMaxW   = 240
	BubblePad    = 12
	BubbleRadius = 14
	TailH        = 12
	LineHeight   = 20
	MaxLines     = 7
)

// Scene is the computed geometry for one frame.
type Scene struct {
	Char      Rect
	Bubble    Rect     // zero W when no bubble
	Lines     []string // the visible lines (at most MaxLines)
	All       []string // every wrapped line; longer than MaxLines = scrollable
	MoreAbove bool     // lines hidden above (draw ↑)
	MoreBelow bool     // lines hidden below (draw ↓)
	TailX     float64  // x of the tail tip (points at the character)
	Right     bool     // character on the right side of the window
}

// ScrollGutter is the space kept at the right of a scrollable bubble for
// the ↑/↓ markers.
const ScrollGutter = 14

// View returns the scene showing lines (a processed copy of All, e.g. with
// dots or typed out) scrolled up from the bottom by up lines. The bubble
// keeps its size; MoreAbove/MoreBelow tell what is hidden.
func (s Scene) View(lines []string, up int) Scene {
	if len(lines) <= MaxLines {
		s.Lines, s.MoreAbove, s.MoreBelow = lines, false, false
		return s
	}
	up = min(max(up, 0), len(lines)-MaxLines)
	start := len(lines) - MaxLines - up
	s.Lines = lines[start : start+MaxLines]
	s.MoreAbove, s.MoreBelow = start > 0, up > 0
	return s
}

// ComputeScene places the character at the bottom of the window (right or
// left, matching the screen corner) and the bubble above it.
func ComputeScene(corner, text string, measure func(string) float64) Scene {
	right := strings.HasSuffix(corner, "right")
	s := Scene{Right: right}
	cx := float64(WindowW - CharW - 8)
	if !right {
		cx = 8
	}
	s.Char = Rect{X: cx, Y: WindowH - CharH, W: CharW, H: CharH}
	if text == "" {
		return s
	}
	lines := Wrap(text, BubbleMaxW-2*BubblePad, measure)
	gutter := 0.0
	if len(lines) > MaxLines { // scrollable: keep room for the ↑/↓ markers
		gutter = ScrollGutter
		lines = Wrap(text, BubbleMaxW-2*BubblePad-gutter, measure)
	}
	w := 0.0
	for _, l := range lines {
		w = max(w, measure(l))
	}
	bw := min(float64(BubbleMaxW), w+2*BubblePad+gutter)
	bw = max(bw, 48)
	bh := float64(min(len(lines), MaxLines))*LineHeight + 2*BubblePad
	bx := s.Char.X + s.Char.W - bw // right-aligned with the character
	if !right {
		bx = s.Char.X
	}
	by := s.Char.Y - TailH - bh - 4 // clear of the upright leaf
	s.Bubble = Rect{X: bx, Y: max(by, 0), W: bw, H: bh}
	s.All = lines
	s.TailX = s.Char.X + s.Char.W/2
	return s.View(lines, 0)
}

// WindowPosition returns the window's top-left on a monitor of size (mw, mh)
// in device-independent pixels.
func WindowPosition(corner string, mw, mh, marginX, marginY int) (int, int) {
	x, y := mw-WindowW-marginX, mh-WindowH-marginY
	if strings.HasSuffix(corner, "left") {
		x = marginX
	}
	if strings.HasPrefix(corner, "top") {
		y = marginY
	}
	return max(x, 0), max(y, 0)
}

// Hit is what a click landed on.
type Hit int

// Click targets.
const (
	HitNone   Hit = iota // nothing drawn there (the system lets such clicks through anyway)
	HitChar              // the character
	HitBubble            // the bubble
)

// HitTest says what is at (x, y), in logical window pixels. The bubble wins
// where the two overlap.
func (s Scene) HitTest(x, y float64) Hit {
	switch {
	case s.Bubble.W > 0 && s.Bubble.Contains(x, y):
		return HitBubble
	case s.Char.Contains(x, y):
		return HitChar
	}
	return HitNone
}
