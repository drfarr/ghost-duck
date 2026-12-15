package art

import (
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestDuckFitsRequestedSize(t *testing.T) {
	for _, w := range []int{8, 15, 24, 40} {
		for _, flip := range []bool{false, true} {
			s := Duck(w, flip)
			lines := strings.Split(s, "\n")
			if len(lines) != (w+1)/2 {
				t.Errorf("w=%d: %d rows, want %d", w, len(lines), (w+1)/2)
			}
			for i, l := range lines {
				if lw := lipgloss.Width(l); lw != w {
					t.Fatalf("w=%d row %d: width %d", w, i, lw)
				}
			}
			if !strings.ContainsAny(s, "▀▄") {
				t.Fatalf("w=%d: no pixels drawn", w)
			}
		}
	}
}

func TestFlipMirrors(t *testing.T) {
	a := strings.Split(Duck(20, false), "\n")
	b := strings.Split(Duck(20, true), "\n")
	// Compare the blank/non-blank outline of the middle row, mirrored.
	shape := func(s string) string {
		var out []rune
		for _, r := range s {
			if r == ' ' {
				out = append(out, '.')
			} else if r == '▀' || r == '▄' {
				out = append(out, '#')
			}
		}
		return string(out)
	}
	reverse := func(s string) string {
		r := []rune(s)
		for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
			r[i], r[j] = r[j], r[i]
		}
		return string(r)
	}
	mid := len(a) / 2
	if shape(a[mid]) != reverse(shape(b[mid])) {
		t.Fatalf("flipped row is not a mirror:\n%s\n%s", shape(a[mid]), shape(b[mid]))
	}
}

func TestSize(t *testing.T) {
	if w, _ := Size(100, 4, 40); w != 8 {
		t.Errorf("short terminal: width %d, want 8", w)
	}
	if w, h := Size(100, 50, 40); w != 40 || h != 20 {
		t.Errorf("big terminal: %dx%d, want 40x20", w, h)
	}
	if w, _ := Size(6, 50, 40); w != 0 {
		t.Errorf("narrow terminal should not fit, got width %d", w)
	}
}
