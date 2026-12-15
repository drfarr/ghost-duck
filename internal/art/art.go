// Package art draws the ghost duck mascot in the terminal using half-block
// characters: each cell shows two vertically stacked pixels, so the sprite
// keeps square pixels at any size.
package art

import (
	"bytes"
	_ "embed"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"
	"sync"

	"github.com/charmbracelet/lipgloss"
)

//go:embed ghostduck.png
var spritePNG []byte

var (
	loadOnce sync.Once
	sprite   *image.NRGBA

	cacheMu sync.Mutex
	cache   = map[[2]int]string{}
)

func load() *image.NRGBA {
	loadOnce.Do(func() {
		img, err := png.Decode(bytes.NewReader(spritePNG))
		if err != nil {
			panic(fmt.Sprintf("art: bad embedded sprite: %v", err))
		}
		b := img.Bounds()
		sprite = image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		for y := 0; y < b.Dy(); y++ {
			for x := 0; x < b.Dx(); x++ {
				sprite.Set(x, y, img.At(b.Min.X+x, b.Min.Y+y))
			}
		}
	})
	return sprite
}

// Size returns the width in cells and height in rows of the largest duck that
// fits in cols x rows, capped at max cells wide. Zero means it doesn't fit.
func Size(cols, rows, max int) (w, h int) {
	w = min(cols, rows*2, max)
	if w < 8 {
		return 0, 0
	}
	return w, (w + 1) / 2
}

// Duck renders the mascot w cells wide, facing right, or left when flip is
// set. Lines are padded to exactly w cells. Results are cached.
func Duck(w int, flip bool) string {
	key := [2]int{w, 0}
	if flip {
		key[1] = 1
	}
	cacheMu.Lock()
	defer cacheMu.Unlock()
	if s, ok := cache[key]; ok {
		return s
	}
	s := render(scale(load(), w), flip)
	cache[key] = s
	return s
}

// scale box-filters src down to a w x w image (the sprite is square).
func scale(src *image.NRGBA, w int) *image.NRGBA {
	n := src.Bounds().Dx()
	dst := image.NewNRGBA(image.Rect(0, 0, w, w))
	for dy := 0; dy < w; dy++ {
		y0, y1 := dy*n/w, max((dy+1)*n/w, dy*n/w+1)
		for dx := 0; dx < w; dx++ {
			x0, x1 := dx*n/w, max((dx+1)*n/w, dx*n/w+1)
			var r, g, b, a, cnt float64
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					c := src.NRGBAAt(x, y)
					fa := float64(c.A) / 255
					r += float64(c.R) * fa
					g += float64(c.G) * fa
					b += float64(c.B) * fa
					a += fa
					cnt++
				}
			}
			if a > 0 {
				dst.SetNRGBA(dx, dy, color.NRGBA{uint8(r / a), uint8(g / a), uint8(b / a), uint8(255 * a / cnt)})
			}
		}
	}
	return dst
}

func render(img *image.NRGBA, flip bool) string {
	w := img.Bounds().Dx()
	h := img.Bounds().Dy()
	at := func(x, y int) (color.NRGBA, bool) {
		if y >= h {
			return color.NRGBA{}, false
		}
		if flip {
			x = w - 1 - x
		}
		c := img.NRGBAAt(x, y)
		return c, c.A >= 128
	}
	hex := func(c color.NRGBA) lipgloss.Color {
		return lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B))
	}

	var b strings.Builder
	for y := 0; y < h; y += 2 {
		if y > 0 {
			b.WriteByte('\n')
		}
		for x := 0; x < w; x++ {
			top, okTop := at(x, y)
			bot, okBot := at(x, y+1)
			switch {
			case okTop && okBot:
				b.WriteString(lipgloss.NewStyle().Foreground(hex(top)).Background(hex(bot)).Render("▀"))
			case okTop:
				b.WriteString(lipgloss.NewStyle().Foreground(hex(top)).Render("▀"))
			case okBot:
				b.WriteString(lipgloss.NewStyle().Foreground(hex(bot)).Render("▄"))
			default:
				b.WriteByte(' ')
			}
		}
	}
	return b.String()
}
