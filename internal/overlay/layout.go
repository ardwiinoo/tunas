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
	Grip      Rect     // the resize grip on the bubble's outer top corner (zero W when no bubble)
	GripHot   bool     // the cursor is on the grip or it is being dragged: drawn in full
	Rows      int      // rows the bubble shows before it scrolls (0 = MaxLines)
	Lines     []string // the visible lines (at most Rows)
	All       []string // every wrapped line; longer than Rows = scrollable
	MoreAbove bool     // lines hidden above (draw ↑)
	MoreBelow bool     // lines hidden below (draw ↓)
	TailX     float64  // x of the tail tip (points at the character)
	Right     bool     // character on the right side of the window
	Below     bool     // the bubble is below the character (Fase 19): the tail points up
	Dots      DotsRow  // the waiting circles (Fase 20); Dots.On is false without them
	TextTop   float64  // the text starts this much lower than usual (the compact bubble's hint)
}

// ScrollGutter is the space kept at the right of a scrollable bubble for
// the ↑/↓ markers.
const ScrollGutter = 14

// RowCount is the number of rows the bubble shows.
func (s Scene) RowCount() int {
	if s.Rows > 0 {
		return s.Rows
	}
	return MaxLines
}

// View returns the scene showing lines (a processed copy of All, e.g. with
// dots or typed out) scrolled up from the bottom by up lines. The bubble
// keeps its size; MoreAbove/MoreBelow tell what is hidden.
func (s Scene) View(lines []string, up int) Scene {
	rows := s.RowCount()
	if len(lines) <= rows {
		s.Lines, s.MoreAbove, s.MoreBelow = lines, false, false
		return s
	}
	up = min(max(up, 0), len(lines)-rows)
	start := len(lines) - rows - up
	s.Lines = lines[start : start+rows]
	s.MoreAbove, s.MoreBelow = start > 0, up > 0
	return s
}

// bubbleLayout is the text and the size of a bubble, before it is placed.
type bubbleLayout struct {
	lines  []string
	w, h   float64
	gutter float64
	rows   int
}

// layoutBubble wraps text for a bubble of at most sz.W wide and sz.Rows() rows.
// The bubble is as wide as its longest line (at most sz.W); with exact it is
// exactly sz.W wide (the owner chose that width).
func layoutBubble(text string, sz BubbleSize, exact bool, measure func(string) float64) bubbleLayout {
	rows := sz.Rows()
	maxW := float64(sz.W)
	lines := Wrap(text, maxW-2*BubblePad, measure)
	gutter := 0.0
	if len(lines) > rows { // scrollable: keep room for the ↑/↓ markers
		gutter = ScrollGutter
		lines = Wrap(text, maxW-2*BubblePad-gutter, measure)
	}
	w := 0.0
	for _, l := range lines {
		w = max(w, measure(l))
	}
	bw := min(maxW, w+2*BubblePad+gutter)
	if exact {
		bw = maxW
	}
	bw = max(bw, 48)
	bh := float64(min(len(lines), rows))*LineHeight + 2*BubblePad
	return bubbleLayout{lines: lines, w: bw, h: bh, gutter: gutter, rows: rows}
}

// BubbleNeed is the window a bubble with this text needs, in logical px: the
// bubble plus the character under it, and the margin at the outer side.
func BubbleNeed(text string, sz BubbleSize, exact bool, measure func(string) float64) (w, h int) {
	if text == "" {
		return 0, 0
	}
	l := layoutBubble(text, sz, exact, measure)
	return int(l.w+0.999) + 8, int(CharH + TailH + 4 + l.h + 0.999)
}

// Layout says where the character is in the window and on which side the bubble goes.
type Layout struct {
	WinW, WinH int
	Char       Rect // the character's box in the window
	Right      bool // the bubble reaches out to the left of the character (it is on the right side of the screen)
	Below      bool // the bubble is below the character
}

// CornerLayout is the layout of a character at the bottom corner of a window.
func CornerLayout(right bool, winW, winH int) Layout {
	return Layout{WinW: winW, WinH: winH, Char: charInWindow(right, winW, winH), Right: right}
}

// ComputeSceneSized places the character at the bottom of a window of winW x
// winH (right or left) and the bubble above it, for the bubble size sz.
func ComputeSceneSized(right bool, winW, winH int, sz BubbleSize, exact bool, text string, measure func(string) float64) Scene {
	return ComputeSceneLaid(CornerLayout(right, winW, winH), sz, exact, text, measure)
}

// ComputeSceneLaid is the scene for any layout: the bubble above the character
// (right aligned with it for a character on the right, left aligned for one on the
// left) or below it, and always inside the window.
func ComputeSceneLaid(l Layout, sz BubbleSize, exact bool, text string, measure func(string) float64) Scene {
	s := Scene{Right: l.Right, Below: l.Below, Rows: sz.Rows(), Char: l.Char}
	if text == "" {
		return s
	}
	bl := layoutBubble(text, sz, exact, measure)
	s.Bubble = placeBubble(l, s.Char, bl.w, bl.h)
	s.Grip = gripRectAt(s.Bubble, l.Right, l.Below)
	s.All = bl.lines
	s.TailX = s.Char.X + s.Char.W/2
	return s.View(bl.lines, 0)
}

// placeBubble is the box of a bubble of w x h: right aligned with the character for a
// character on the right, left aligned for one on the left, above it or below it, and
// inside the window.
func placeBubble(l Layout, char Rect, w, h float64) Rect {
	bx := char.X + char.W - w // right-aligned with the character
	if !l.Right {
		bx = char.X
	}
	bx = max(min(bx, float64(l.WinW)-w), 0)
	var by float64
	if l.Below {
		by = char.Y + char.H + TailH + 4
	} else {
		by = max(char.Y-TailH-h-4, 0) // clear of the upright leaf
	}
	return Rect{X: bx, Y: by, W: w, H: h}
}

// gripRectAt is the grip's box: at the outer corner of the bubble that is farthest from
// the character: the top one for a bubble above the character, the bottom one for a
// bubble below it (so that the corner follows the cursor when the bubble grows).
func gripRectAt(b Rect, right, below bool) Rect {
	x := b.X + b.W - gripInset - GripSize
	if right {
		x = b.X + gripInset
	}
	y := b.Y + gripInset
	if below {
		y = b.Y + b.H - gripInset - GripSize
	}
	return Rect{X: x, Y: y, W: GripSize, H: GripSize}
}

// ComputeScene places the character at the bottom of the basic window (right or
// left, matching the screen corner) and the bubble above it, at the default size.
func ComputeScene(corner, text string, measure func(string) float64) Scene {
	return ComputeSceneSized(strings.HasSuffix(corner, "right"), WindowW, WindowH, DefaultBubble, false, text, measure)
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
	HitGrip              // the resize grip of the bubble
)

// HitTest says what is at (x, y), in logical window pixels. The grip wins over
// the bubble, and the bubble over the character where they overlap.
func (s Scene) HitTest(x, y float64) Hit {
	switch {
	case s.Bubble.W > 0 && s.Grip.W > 0 && s.Grip.Contains(x, y):
		return HitGrip
	case s.Bubble.W > 0 && s.Bubble.Contains(x, y):
		return HitBubble
	case s.Char.Contains(x, y):
		return HitChar
	}
	return HitNone
}
