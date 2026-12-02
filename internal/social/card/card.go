// Package card draws flashback share images on the server, the same
// 1080 × 1920 cards the share sheet draws in the browser
// (web/src/recap/cards.ts), so scheduled posts look like shared ones. Keep
// the two in step.
package card

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"unicode/utf16"
)

const (
	W     = 1080
	H     = 1920
	pad   = 96.0
	inner = W - pad*2
)

// Variant is one card.
type Variant string

const (
	Overview Variant = "overview"
	Artists  Variant = "artist"
	Tracks   Variant = "tracks"
	Albums   Variant = "albums"
)

// AllVariants in share-sheet order.
var AllVariants = []Variant{Overview, Artists, Tracks, Albums}

// Label is the variant's name in the share sheet.
func (v Variant) Label() string {
	switch v {
	case Artists:
		return "Artists"
	case Tracks:
		return "Tracks"
	case Albums:
		return "Albums"
	}
	return "Overview"
}

// Item is a top-list entry, as GET /api/v1/stats/recap returns it.
type Item struct {
	Name   string  `json:"name"`
	Artist *string `json:"artist,omitempty"`
	ID     *int64  `json:"id,omitempty"`
	Plays  int64   `json:"plays"`
	Image  string  `json:"image,omitempty"`
}

// Recap is the part of the recap JSON the cards use.
type Recap struct {
	Period string `json:"period"`
	From   string `json:"from"`
	To     string `json:"to"`
	Totals struct {
		Plays      int64 `json:"plays"`
		ListenedMs int64 `json:"listened_ms"`
	} `json:"totals"`
	Top struct {
		Artists []Item `json:"artists"`
		Tracks  []Item `json:"tracks"`
		Albums  []Item `json:"albums"`
	} `json:"top"`
}

// Variants are the cards r has something to show for.
func Variants(r Recap) []Variant {
	var out []Variant
	for _, v := range AllVariants {
		ok := r.Totals.Plays > 0
		switch v {
		case Artists:
			ok = len(r.Top.Artists) > 0
		case Tracks:
			ok = len(r.Top.Tracks) > 0
		case Albums:
			ok = len(r.Top.Albums) > 0
		}
		if ok {
			out = append(out, v)
		}
	}
	return out
}

// Palette is the card's colours as #rrggbb.
type Palette struct {
	BG     string `json:"bg"`
	BG2    string `json:"bg2"`
	FG     string `json:"fg"`
	Accent string `json:"accent"`
}

// DefaultPalette is the share sheet's Dark style.
var DefaultPalette = Palette{BG: "#121115", BG2: "#26212d", FG: "#ffffff", Accent: "#b49cff"}

// Opts are what the card shows besides the recap.
type Opts struct {
	Palette Palette
	Name    string // the owner's display name
	Avatar  string // image source for Load, "" for none
	Link    string // the site's address, "" for none
	Period  string // "November 2026"
}

// Loader returns the image at src, or nil.
type Loader func(src string) image.Image

// Draw draws variant v.
func Draw(v Variant, r Recap, o Opts, load Loader) *image.RGBA {
	r = tidy(r)
	o.Name = strings.TrimSpace(o.Name)
	d := newDrawer(W, H, pad, o, artFor(v, r), load)
	d.header(o)
	switch v {
	case Overview:
		d.overview(r)
	case Artists:
		d.topTen(r.Top.Artists, "Top artists", true)
	case Tracks:
		d.topTen(r.Top.Tracks, "Top tracks", false)
	case Albums:
		d.topTen(r.Top.Albums, "Top albums", false)
	}
	d.footer(o)
	return d.c.img
}

func tidy(r Recap) Recap {
	t := func(xs []Item) []Item {
		out := make([]Item, len(xs))
		for i, x := range xs {
			x.Name = strings.TrimSpace(x.Name)
			if x.Artist != nil {
				a := strings.TrimSpace(*x.Artist)
				x.Artist = &a
			}
			out[i] = x
		}
		return out
	}
	r.Top.Artists, r.Top.Tracks, r.Top.Albums = t(r.Top.Artists), t(r.Top.Tracks), t(r.Top.Albums)
	return r
}

func artFor(v Variant, r Recap) []Item {
	first := func(xs []Item) []Item {
		if len(xs) > 0 {
			return xs[:1:1]
		}
		return nil
	}
	ten := func(xs []Item) []Item { return xs[:min(10, len(xs))] }
	switch v {
	case Overview:
		return append(append(first(r.Top.Artists), first(r.Top.Albums)...), first(r.Top.Tracks)...)
	case Artists:
		return ten(r.Top.Artists)
	case Tracks:
		return ten(r.Top.Tracks)
	case Albums:
		return ten(r.Top.Albums)
	}
	return nil
}

func key(it Item) string {
	id := ""
	if it.ID != nil {
		id = strconv.FormatInt(*it.ID, 10)
	}
	return id + "|" + it.Name + "|" + it.Image
}

func me(o Opts) Item { return Item{Name: o.Name, Image: o.Avatar} }

// ---------- Colours ----------

type palette struct{ bg, bg2, fg, accent color.RGBA }

func parsePalette(p Palette) palette {
	d := DefaultPalette
	pick := func(s, def string) color.RGBA {
		if c, ok := hex(s); ok {
			return c
		}
		c, _ := hex(def)
		return c
	}
	return palette{pick(p.BG, d.BG), pick(p.BG2, d.BG2), pick(p.FG, d.FG), pick(p.Accent, d.Accent)}
}

func hex(s string) (color.RGBA, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) == 3 {
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2]})
	}
	if len(s) != 6 {
		return color.RGBA{}, false
	}
	n, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return color.RGBA{}, false
	}
	return color.RGBA{uint8(n >> 16), uint8(n >> 8), uint8(n), 255}, true
}

// ValidHex reports whether s is a #rgb or #rrggbb colour.
func ValidHex(s string) bool { _, ok := hex(s); return ok && strings.HasPrefix(s, "#") }

func withAlpha(c color.RGBA, a float64) color.NRGBA {
	return color.NRGBA{c.R, c.G, c.B, uint8(math.Round(255 * math.Max(0, math.Min(1, a))))}
}

// hue matches format.ts: a stable hue per name (over UTF-16 code units).
func hue(s string) int {
	var h uint32
	for _, u := range utf16.Encode([]rune(s)) {
		h = h*31 + uint32(u)
	}
	return int(h % 360)
}

func hsl(h, s, l float64) color.RGBA {
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := l - c/2
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	f := func(v float64) uint8 { return uint8(math.Round((v + m) * 255)) }
	return color.RGBA{f(r), f(g), f(b), 255}
}

var white = color.RGBA{255, 255, 255, 255}

// ---------- Drawing ----------

type drawer struct {
	c         *canvas
	f         *fonts
	p         palette
	art       map[string]image.Image
	w, h, pad float64 // the image's size and the margin the header and footer sit in
}

// newDrawer starts an image of w × h with the background drawn and the
// artwork for items (and the avatar) loaded.
func newDrawer(w, h int, margin float64, o Opts, items []Item, load Loader) *drawer {
	d := &drawer{c: newCanvas(w, h), f: loadFonts(), p: parsePalette(o.Palette), art: map[string]image.Image{},
		w: float64(w), h: float64(h), pad: margin}
	if o.Avatar != "" {
		items = append(items[:len(items):len(items)], me(o))
	}
	for _, it := range items {
		k := key(it)
		if _, ok := d.art[k]; ok || it.Image == "" || load == nil {
			continue
		}
		d.art[k] = load(it.Image)
	}
	d.background()
	return d
}

func (d *drawer) background() {
	d.c.fillRect(0, 0, d.w, d.h, linear{p0: pt{0, 0}, p1: pt{d.w * 0.4, d.h}, c0: d.p.bg, c1: d.p.bg2})
}

type textOpts struct {
	align string // "left" (default), "right", "center"
	max   float64
	color *color.RGBA
}

// text draws s; alpha is 1 for primary text, lower for secondary.
func (d *drawer) text(s string, x, y, size float64, weight int, alpha float64, o textOpts) {
	if o.max > 0 {
		s = d.fit(s, size, weight, o.max)
	}
	col := d.p.fg
	if o.color != nil {
		col = *o.color
	}
	switch o.align {
	case "right":
		x -= d.f.measure(s, size, weight)
	case "center":
		x -= d.f.measure(s, size, weight) / 2
	}
	d.f.drawText(d.c.img, s, x, y, size, weight, withAlpha(col, alpha))
}

// fit cuts s with an ellipsis to fit max pixels.
func (d *drawer) fit(s string, size float64, weight int, max float64) string {
	if d.f.measure(s, size, weight) <= max {
		return s
	}
	gs := graphemes(s)
	cut := func(n int) string { return strings.TrimRight(strings.Join(gs[:n], ""), " ") + "…" }
	lo, hi := 0, len(gs)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if d.f.measure(cut(mid), size, weight) <= max {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return cut(lo)
}

// sizeFor is the largest size up to size at which s fits max, down to min.
func (d *drawer) sizeFor(s string, size float64, weight int, max float64) float64 {
	min := size / 2
	for ; size > min; size -= 2 {
		if d.f.measure(s, size, weight) <= max {
			break
		}
	}
	return size
}

func (d *drawer) cover(it Item, x, y, size float64, round bool) {
	clip := &path{}
	if round {
		clip.circle(x+size/2, y+size/2, size/2)
	} else {
		clip.roundRect(x, y, size, size, math.Max(8, size*0.04))
	}
	if img := d.art[key(it)]; img != nil {
		d.c.image(img, x, y, size, clip)
		return
	}
	d.c.fill(clip, image.NewUniform(hsl(float64(hue(nonEmpty(it.Name))), 0.32, 0.34)), 1)
	fs := math.Round(size * 0.38)
	g := initial(it.Name)
	// Canvas "middle" baseline: centre of the em box, near enough.
	d.f.drawText(d.c.img, g, x+size/2-d.f.measure(g, fs, 600)/2, y+size/2+size*0.02+fs*0.35, fs, 600, withAlpha(white, 0.85))
}

func nonEmpty(s string) string {
	if s == "" {
		return "?"
	}
	return s
}

func initial(s string) string {
	gs := graphemes(strings.TrimSpace(s))
	if len(gs) == 0 {
		return "?"
	}
	up := strings.ToUpper(gs[0])
	if len(graphemes(up)) == 1 {
		return up
	}
	return gs[0]
}

// header: "Uni's November 2026", the name stronger; the avatar on the right.
func (d *drawer) header(o Opts) {
	pad, size := d.pad, 80.0
	y := pad + 44
	if o.Avatar != "" {
		d.cover(me(o), d.w-pad-size, pad+30-size/2, size, true)
	}
	x, max := pad, d.w-pad*2
	if o.Avatar != "" {
		max -= size + 32
	}
	if o.Name != "" {
		who := d.fit(o.Name, 40, 600, max/2) + "’s "
		d.text(who, x, y, 40, 600, 1, textOpts{})
		w := d.f.measure(who, 40, 600)
		x += w
		max -= w
	}
	d.text(o.Period, x, y, 40, 600, 0.62, textOpts{max: max})
}

func (d *drawer) footer(o Opts) {
	pad := d.pad
	y := d.h - pad
	d.text("Younithm", pad, y, 36, 700, 1, textOpts{})
	if o.Link != "" {
		d.text(o.Link, d.w-pad, y, 30, 400, 0.62, textOpts{align: "right", max: (d.w - pad*2) / 2})
	}
}

// FmtNum formats n like Intl.NumberFormat in English: 12,345.
func FmtNum(n float64) string {
	v := int64(math.Round(n))
	neg := v < 0
	if neg {
		v = -v
	}
	s := strconv.FormatInt(v, 10)
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// Plays is "1 play" or "12 plays".
func Plays(n int64) string {
	if n == 1 {
		return "1 play"
	}
	return FmtNum(float64(n)) + " plays"
}

// Minutes listened in r.
func Minutes(r Recap) float64 { return float64(r.Totals.ListenedMs) / 60000 }

// Lucide icons in their 24 × 24 grid, as strokes.
var (
	iconMinutes = stroke{circles: [][3]float64{{12, 12, 10}}, lines: [][]pt{{{12, 6}, {12, 12}, {16, 14}}}}
	iconPlays   = stroke{lines: [][]pt{{{6, 3}, {20, 12}, {6, 21}, {6, 3}}}}
	iconArtists = stroke{
		circles: [][3]float64{{9, 7, 4}},
		lines: [][]pt{
			cat([]pt{{16, 21}, {16, 19}}, arc(12, 19, 4, 0, -math.Pi/2), []pt{{6, 15}}, arc(6, 19, 4, -math.Pi/2, -math.Pi), []pt{{2, 21}}),
			cat([]pt{{22, 21}, {22, 19}}, arc(18, 19, 4, 0, -math.Acos(0.25))),
			arc(15, 7, 4, -math.Asin(3.87/4), math.Asin(3.875/4)),
		},
	}
	iconTracks = stroke{circles: [][3]float64{{6, 18, 3}, {18, 16, 3}}, lines: [][]pt{{{9, 18}, {9, 5}, {21, 3}, {21, 16}}}}
)

func cat(parts ...[]pt) []pt {
	var out []pt
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func (d *drawer) icon(s stroke, x, y, size float64) {
	k := size / 24
	t := stroke{}
	for _, l := range s.lines {
		var nl []pt
		for _, q := range l {
			nl = append(nl, pt{x + q.x*k, y + q.y*k})
		}
		t.lines = append(t.lines, nl)
	}
	for _, c := range s.circles {
		t.circles = append(t.circles, [3]float64{x + c[0]*k, y + c[1]*k, c[2] * k})
	}
	d.c.stroke(t, 2*k, d.p.accent, 1)
}

// playCount: a count with a small filled play glyph before it, ending at x.
func (d *drawer) playCount(n int64, x, y, size, alpha float64) {
	d.playCountIn(n, x, y, size, alpha, d.p.fg)
}

func (d *drawer) playCountIn(n int64, x, y, size, alpha float64, col color.RGBA) {
	s := FmtNum(float64(n))
	d.text(s, x, y, size, 600, alpha, textOpts{align: "right", color: &col})
	w, g := d.f.measure(s, size, 600), size*0.62
	ox, oy, k := x-w-g-size*0.3, y-size*0.36-g/2, g/24
	p := &path{}
	p.moveTo(ox+5*k, oy+2*k)
	p.lineTo(ox+22*k, oy+12*k)
	p.lineTo(ox+5*k, oy+22*k)
	p.close()
	d.c.fill(p, image.NewUniform(col), alpha)
}

// captioned: artwork with its label and name over a dark fade at the bottom.
func (d *drawer) captioned(it Item, label string, x, y, size float64) {
	d.cover(it, x, y, size, false)
	clip := &path{}
	clip.roundRect(x, y, size, size, math.Max(8, size*0.04))
	d.c.fill(clip, linear{p0: pt{0, y + size*0.3}, p1: pt{0, y + size}, c0: color.RGBA{}, c1: color.RGBA{0, 0, 0, 224}}, 1)
	big := size > 400
	p, nameSize, labelSize := 22.0, 34.0, 24.0
	if big {
		p, nameSize, labelSize = 32, 52, 30
	}
	d.text(it.Name, x+p, y+size-p, nameSize, 800, 1, textOpts{max: size - p*2, color: &white})
	d.text(label, x+p, y+size-p-nameSize-6, labelSize, 500, 0.8, textOpts{max: size - p*2, color: &white})
}

func (d *drawer) overview(r Recap) {
	top, gap := 220.0, 24.0
	big := (inner - gap/2) / 1.5
	small := (big - gap) / 2
	if len(r.Top.Artists) > 0 {
		d.captioned(r.Top.Artists[0], "Top artist", pad, top, big)
	}
	if len(r.Top.Albums) > 0 {
		d.captioned(r.Top.Albums[0], "Top album", pad+big+gap, top, small)
	}
	if len(r.Top.Tracks) > 0 {
		d.captioned(r.Top.Tracks[0], "Top track", pad+big+gap, top+small+gap, small)
	}

	half := inner / 2
	right := pad + half + 32
	y := top + big + 96
	stat := func(ic stroke, n float64, label string, x float64) {
		d.icon(ic, x, y+26, 64)
		s, max := FmtNum(n), half-130
		d.text(s, x+96, y+64, d.sizeFor(s, 80, 800, max), 800, 1, textOpts{max: max})
		d.text(label, x+96, y+112, 32, 500, 0.62, textOpts{})
	}
	stat(iconPlays, float64(r.Totals.Plays), "Plays", pad)
	stat(iconMinutes, Minutes(r), "Minutes", right)

	y += 248
	colW := half - 32
	col := func(ic stroke, title string, items []Item, x float64) {
		d.icon(ic, x, y-34, 40)
		d.text(title, x+60, y, 38, 700, 1, textOpts{})
		for i, it := range items[:min(5, len(items))] {
			ry := y + 80 + float64(i)*104
			d.text(strconv.Itoa(i+1), x, ry, 36, 700, 0.38, textOpts{})
			d.text(it.Name, x+52, ry, 36, 600, 1, textOpts{max: colW - 52})
			d.text(Plays(it.Plays), x+52, ry+38, 28, 500, 0.62, textOpts{max: colW - 52})
		}
	}
	col(iconArtists, "Top artists", r.Top.Artists, pad)
	col(iconTracks, "Top tracks", r.Top.Tracks, right)
}

func (d *drawer) topTen(items []Item, title string, round bool) {
	d.text(title, pad, 250, 48, 700, 1, textOpts{})
	row, thumb := 144.0, 112.0
	for i, it := range items[:min(10, len(items))] {
		top := 310 + float64(i)*row
		mid := top + thumb/2
		d.text(strconv.Itoa(i+1), pad, mid+14, 38, 700, 0.38, textOpts{})
		d.cover(it, pad+72, top, thumb, round)
		tx := pad + 72 + thumb + 32
		tw := W - pad - tx - 160
		if it.Artist != nil && *it.Artist != "" {
			d.text(it.Name, tx, mid-4, 40, 600, 1, textOpts{max: tw})
			d.text(*it.Artist, tx, mid+38, 30, 400, 0.62, textOpts{max: tw})
		} else {
			d.text(it.Name, tx, mid+14, 40, 600, 1, textOpts{max: tw})
		}
		d.playCount(it.Plays, W-pad, mid+12, 34, 0.62)
	}
}

// Alt describes variant v for screen readers.
func Alt(v Variant, r Recap, period string) string {
	list := func(title string, xs []Item, n int) string {
		var parts []string
		for i, x := range xs[:min(n, len(xs))] {
			s := x.Name
			if x.Artist != nil && *x.Artist != "" {
				s += " by " + *x.Artist
			}
			parts = append(parts, fmt.Sprintf("%d. %s (%s)", i+1, s, Plays(x.Plays)))
		}
		return title + ": " + strings.Join(parts, ", ") + "."
	}
	switch v {
	case Artists:
		return list("Top artists, "+period, r.Top.Artists, 10)
	case Tracks:
		return list("Top tracks, "+period, r.Top.Tracks, 10)
	case Albums:
		return list("Top albums, "+period, r.Top.Albums, 10)
	}
	s := fmt.Sprintf("Flashback, %s: %s, %s minutes.", period, Plays(r.Totals.Plays), FmtNum(Minutes(r)))
	if len(r.Top.Artists) > 0 {
		s += " " + list("Top artists", r.Top.Artists, 5)
	}
	if len(r.Top.Tracks) > 0 {
		s += " " + list("Top tracks", r.Top.Tracks, 5)
	}
	return s
}
