package card

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
)

// The grid share image: top albums or artists as a square of artwork,
// ported from web/src/recap/grid.ts. Keep the two in step.

// Grid is how the grid is drawn.
type Grid struct {
	Kind     string `json:"kind"`     // "albums" or "artists"
	Size     int    `json:"size"`     // 3, 4 or 5 across
	Captions string `json:"captions"` // "none", "tiles" or "list"
}

// DefaultGrid is the share sheet's starting grid.
var DefaultGrid = Grid{Kind: "albums", Size: 3, Captions: "none"}

// Valid reports whether g's fields are ones the share sheet offers.
func (g Grid) Valid() bool {
	return (g.Kind == "albums" || g.Kind == "artists") && g.Size >= 3 && g.Size <= 5 &&
		(g.Captions == "none" || g.Captions == "tiles" || g.Captions == "list")
}

// GridSize is the image's size: portrait, or landscape with a list beside.
func GridSize(g Grid) (int, int) {
	if g.Captions == "list" {
		return 1920, 1080
	}
	return 1080, 1350
}

const (
	gridPad = 64.0
	gridGap = 8.0
	gridTop = 200.0
)

// GridItems are the entries g shows from r, falling back to the other kind
// when g's has none. kind is the one used, "" when neither has any.
func GridItems(r Recap, g Grid) (items []Item, kind string) {
	pick := func(k string) []Item {
		if k == "artists" {
			return r.Top.Artists
		}
		return r.Top.Albums
	}
	other := map[string]string{"albums": "artists", "artists": "albums"}[g.Kind]
	for _, k := range []string{g.Kind, other} {
		if xs := pick(k); len(xs) > 0 {
			return xs[:min(len(xs), g.Size*g.Size)], k
		}
	}
	return nil, ""
}

// DrawGrid draws the grid image.
func DrawGrid(r Recap, o Opts, g Grid, load Loader) *image.RGBA {
	if !g.Valid() {
		g = DefaultGrid
	}
	r = tidy(r)
	o.Name = strings.TrimSpace(o.Name)
	items, _ := GridItems(r, g)
	w, h := GridSize(g)
	d := newDrawer(w, h, gridPad, o, items, load)
	d.header(o)
	side := float64(w) - gridPad*2
	if g.Captions == "list" {
		side = float64(h) - gridTop - 136
	}
	n := float64(g.Size)
	cell := (side - gridGap*(n-1)) / n
	for i := 0; i < g.Size*g.Size; i++ {
		x := gridPad + float64(i%g.Size)*(cell+gridGap)
		y := gridTop + float64(i/g.Size)*(cell+gridGap)
		if i >= len(items) {
			d.emptyCell(x, y, cell)
			continue
		}
		d.cover(items[i], x, y, cell, false)
		if g.Captions == "tiles" {
			d.tileCaption(items[i], x, y, cell)
		}
	}
	if g.Captions == "list" {
		d.gridList(items, gridPad+side+gridPad, gridTop, float64(w)-gridPad*3-side, side)
	}
	d.footer(o)
	return d.c.img
}

func (d *drawer) emptyCell(x, y, size float64) {
	p := &path{}
	p.roundRect(x, y, size, size, math.Max(8, size*0.04))
	d.c.fill(p, image.NewUniform(d.p.fg), 0.08)
}

func (d *drawer) tileCaption(it Item, x, y, size float64) {
	clip := &path{}
	clip.roundRect(x, y, size, size, math.Max(8, size*0.04))
	d.c.fill(clip, linear{p0: pt{0, y + size*0.45}, p1: pt{0, y + size}, c0: color.RGBA{}, c1: color.RGBA{0, 0, 0, 217}}, 1)
	p := math.Round(size * 0.07)
	name, sub := math.Round(size*0.085), math.Round(size*0.07)
	max, base := size-p*2, y+size-p
	if it.Artist != nil && *it.Artist != "" {
		d.text(*it.Artist, x+p, base, sub, 500, 0.8, textOpts{max: max, color: &white})
		d.text(it.Name, x+p, base-sub-name*0.3, name, 700, 1, textOpts{max: max, color: &white})
	} else {
		d.text(it.Name, x+p, base, name, 700, 1, textOpts{max: max, color: &white})
	}
	d.playsPill(it.Plays, x+size, y, size)
}

// playsPill is the play count on a dark pill in a tile's top right corner.
func (d *drawer) playsPill(n int64, right, top, size float64) {
	s, inset := math.Round(size*0.065), math.Round(size*0.04)
	px := s * 0.55
	w := d.f.measure(FmtNum(float64(n)), s, 600) + s*0.92 + px*2
	h := s * 1.7
	x, y := right-inset-w, top+inset
	p := &path{}
	p.roundRect(x, y, w, h, h/2)
	d.c.fill(p, image.NewUniform(color.RGBA{0, 0, 0, 255}), 0.6)
	d.playCountIn(n, right-inset-px, y+h/2+s*0.36, s, 1, white)
}

// gridList: ranked rows in one column, or two past nine.
func (d *drawer) gridList(items []Item, x, y, w, h float64) {
	cols := 1
	if len(items) > 9 {
		cols = 2
	}
	per := max(1, (len(items)+cols-1)/cols)
	gap := 48.0
	colW := (w - gap*float64(cols-1)) / float64(cols)
	row := h / float64(max(per, 5))
	size := math.Min(34, math.Round(row*0.36))
	sub := math.Round(size * 0.8)
	for i, it := range items {
		cx := x + float64(i/per)*(colW+gap)
		mid := y + float64(i%per)*row + row/2
		rank, tw := size*1.7, colW-size*1.7-size*3.6
		d.text(strconv.Itoa(i+1), cx, mid+size*0.36, size, 700, 0.38, textOpts{})
		if it.Artist != nil && *it.Artist != "" {
			d.text(it.Name, cx+rank, mid-size*0.12, size, 600, 1, textOpts{max: tw})
			d.text(*it.Artist, cx+rank, mid+sub*1.05, sub, 400, 0.62, textOpts{max: tw})
		} else {
			d.text(it.Name, cx+rank, mid+size*0.36, size, 600, 1, textOpts{max: tw})
		}
		d.playCount(it.Plays, cx+colW, mid+size*0.36, sub, 0.62)
	}
}

// GridAlt describes the grid for screen readers.
func GridAlt(r Recap, g Grid, period string) string {
	items, kind := GridItems(r, g)
	title := "Top albums"
	if kind == "artists" {
		title = "Top artists"
	}
	var parts []string
	for i, x := range items {
		s := x.Name
		if x.Artist != nil && *x.Artist != "" {
			s += " by " + *x.Artist
		}
		parts = append(parts, strconv.Itoa(i+1)+". "+s+" ("+Plays(x.Plays)+")")
	}
	return title + ", " + period + ": " + strings.Join(parts, ", ") + "."
}
