package card

import (
	"image"
	"image/color"
	"image/draw"
	"math"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/vector"
)

// The few canvas operations the cards use, on an RGBA image: filled paths
// (with a solid colour, a gradient or an image), clipping to a rounded
// rectangle or circle, and round-capped strokes.

type pt struct{ x, y float64 }

// path is a closed outline in image pixels.
type path struct {
	segs []seg
}

type seg struct {
	op        byte // 'M', 'L', 'C', 'Z'
	p, c1, c2 pt
}

func (p *path) moveTo(x, y float64) { p.segs = append(p.segs, seg{op: 'M', p: pt{x, y}}) }
func (p *path) lineTo(x, y float64) { p.segs = append(p.segs, seg{op: 'L', p: pt{x, y}}) }
func (p *path) cubeTo(x1, y1, x2, y2, x, y float64) {
	p.segs = append(p.segs, seg{op: 'C', c1: pt{x1, y1}, c2: pt{x2, y2}, p: pt{x, y}})
}
func (p *path) close() { p.segs = append(p.segs, seg{op: 'Z'}) }

// kappa places cubic control points for a quarter circle.
const kappa = 0.5522847498

func (p *path) circle(cx, cy, r float64) {
	k := r * kappa
	p.moveTo(cx+r, cy)
	p.cubeTo(cx+r, cy+k, cx+k, cy+r, cx, cy+r)
	p.cubeTo(cx-k, cy+r, cx-r, cy+k, cx-r, cy)
	p.cubeTo(cx-r, cy-k, cx-k, cy-r, cx, cy-r)
	p.cubeTo(cx+k, cy-r, cx+r, cy-k, cx+r, cy)
	p.close()
}

func (p *path) roundRect(x, y, w, h, r float64) {
	r = math.Min(r, math.Min(w, h)/2)
	k := r * kappa
	p.moveTo(x+r, y)
	p.lineTo(x+w-r, y)
	p.cubeTo(x+w-r+k, y, x+w, y+r-k, x+w, y+r)
	p.lineTo(x+w, y+h-r)
	p.cubeTo(x+w, y+h-r+k, x+w-r+k, y+h, x+w-r, y+h)
	p.lineTo(x+r, y+h)
	p.cubeTo(x+r-k, y+h, x, y+h-r+k, x, y+h-r)
	p.lineTo(x, y+r)
	p.cubeTo(x, y+r-k, x+r-k, y, x+r, y)
	p.close()
}

// bounds is the pixel box p covers.
func (p *path) bounds() image.Rectangle {
	x0, y0, x1, y1 := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	see := func(q pt) {
		x0, y0, x1, y1 = math.Min(x0, q.x), math.Min(y0, q.y), math.Max(x1, q.x), math.Max(y1, q.y)
	}
	for _, s := range p.segs {
		if s.op == 'Z' {
			continue
		}
		see(s.p)
		if s.op == 'C' {
			see(s.c1)
			see(s.c2)
		}
	}
	if x0 > x1 {
		return image.Rectangle{}
	}
	return image.Rect(int(math.Floor(x0)), int(math.Floor(y0)), int(math.Ceil(x1))+1, int(math.Ceil(y1))+1)
}

// mask rasterises p (nonzero, antialiased) into an alpha mask covering the
// part of its box inside within.
func (p *path) mask(within image.Rectangle) *image.Alpha {
	b := p.bounds().Intersect(within)
	m := image.NewAlpha(b)
	if b.Empty() {
		return m
	}
	z := vector.NewRasterizer(b.Dx(), b.Dy())
	ox, oy := float32(b.Min.X), float32(b.Min.Y)
	f := func(q pt) (float32, float32) { return float32(q.x) - ox, float32(q.y) - oy }
	for _, s := range p.segs {
		switch s.op {
		case 'M':
			z.MoveTo(f(s.p))
		case 'L':
			z.LineTo(f(s.p))
		case 'C':
			x1, y1 := f(s.c1)
			x2, y2 := f(s.c2)
			x, y := f(s.p)
			z.CubeTo(x1, y1, x2, y2, x, y)
		case 'Z':
			z.ClosePath()
		}
	}
	z.Draw(m, b, image.Opaque, image.Point{})
	return m
}

// canvas is the card being drawn.
type canvas struct {
	img *image.RGBA
}

func newCanvas(w, h int) *canvas { return &canvas{img: image.NewRGBA(image.Rect(0, 0, w, h))} }

// fill paints src through p at the given opacity.
func (c *canvas) fill(p *path, src image.Image, alpha float64) {
	m := p.mask(c.img.Bounds())
	if alpha < 1 {
		scaleAlpha(m, alpha)
	}
	draw.DrawMask(c.img, m.Rect, src, m.Rect.Min, m, m.Rect.Min, draw.Over)
}

func scaleAlpha(m *image.Alpha, a float64) {
	for i, v := range m.Pix {
		m.Pix[i] = uint8(float64(v)*a + 0.5)
	}
}

// image draws img cropped to a centred square into the square at (x, y),
// clipped to clip.
func (c *canvas) image(img image.Image, x, y, size float64, clip *path) {
	sb := img.Bounds()
	s := min(sb.Dx(), sb.Dy())
	crop := image.Rect(sb.Min.X+(sb.Dx()-s)/2, sb.Min.Y+(sb.Dy()-s)/2, 0, 0)
	crop.Max = crop.Min.Add(image.Pt(s, s))
	dst := image.Rect(int(math.Floor(x)), int(math.Floor(y)), int(math.Ceil(x+size)), int(math.Ceil(y+size)))
	tmp := image.NewRGBA(dst)
	xdraw.CatmullRom.Scale(tmp, dst, img, crop, xdraw.Src, nil)
	m := clip.mask(dst.Intersect(c.img.Bounds()))
	draw.DrawMask(c.img, m.Rect, tmp, m.Rect.Min, m, m.Rect.Min, draw.Over)
}

// stroke draws round-capped, round-joined polylines and circles of width w.
type stroke struct {
	lines   [][]pt
	circles [][3]float64 // cx, cy, r
}

func (c *canvas) stroke(s stroke, w float64, col color.Color, alpha float64) {
	b := c.img.Bounds()
	m := image.NewAlpha(b)
	add := func(p *path) {
		pm := p.mask(b)
		draw.DrawMask(m, pm.Rect, image.Opaque, image.Point{}, pm, pm.Rect.Min, draw.Over)
	}
	hw := w / 2
	for _, l := range s.lines {
		for i, q := range l {
			dot := &path{}
			dot.circle(q.x, q.y, hw)
			add(dot)
			if i == 0 {
				continue
			}
			a := l[i-1]
			dx, dy := q.x-a.x, q.y-a.y
			n := math.Hypot(dx, dy)
			if n == 0 {
				continue
			}
			nx, ny := -dy/n*hw, dx/n*hw
			r := &path{}
			r.moveTo(a.x+nx, a.y+ny)
			r.lineTo(q.x+nx, q.y+ny)
			r.lineTo(q.x-nx, q.y-ny)
			r.lineTo(a.x-nx, a.y-ny)
			r.close()
			add(r)
		}
	}
	for _, ci := range s.circles {
		// A ring: the outer circle less the inner one, wound the other way.
		ring := &path{}
		ring.circle(ci[0], ci[1], ci[2]+hw)
		inner := &path{}
		inner.circle(ci[0], ci[1], ci[2]-hw)
		ring.segs = append(ring.segs, reverse(inner).segs...)
		add(ring)
	}
	if alpha < 1 {
		scaleAlpha(m, alpha)
	}
	draw.DrawMask(c.img, b, image.NewUniform(col), image.Point{}, m, image.Point{}, draw.Over)
}

// reverse returns a closed single-contour path traced the other way.
func reverse(p *path) *path {
	if len(p.segs) < 2 {
		return p
	}
	// Collect the points: start, then each segment's end (and controls).
	start := p.segs[0].p
	type piece struct {
		op       byte
		from, to pt
		c1, c2   pt
	}
	var pieces []piece
	cur := start
	for _, s := range p.segs[1:] {
		switch s.op {
		case 'L':
			pieces = append(pieces, piece{op: 'L', from: cur, to: s.p})
			cur = s.p
		case 'C':
			pieces = append(pieces, piece{op: 'C', from: cur, to: s.p, c1: s.c1, c2: s.c2})
			cur = s.p
		}
	}
	out := &path{}
	out.moveTo(cur.x, cur.y)
	for i := len(pieces) - 1; i >= 0; i-- {
		q := pieces[i]
		if q.op == 'L' {
			out.lineTo(q.from.x, q.from.y)
		} else {
			out.cubeTo(q.c2.x, q.c2.y, q.c1.x, q.c1.y, q.from.x, q.from.y)
		}
	}
	out.close()
	return out
}

// arc samples a circular arc from angle a0 to a1 (radians, y down).
func arc(cx, cy, r, a0, a1 float64) []pt {
	n := int(math.Ceil(math.Abs(a1-a0) / (math.Pi / 16)))
	if n < 2 {
		n = 2
	}
	out := make([]pt, 0, n+1)
	for i := 0; i <= n; i++ {
		a := a0 + (a1-a0)*float64(i)/float64(n)
		out = append(out, pt{cx + r*math.Cos(a), cy + r*math.Sin(a)})
	}
	return out
}

// linear is a two-stop linear gradient from p0 to p1.
type linear struct {
	p0, p1 pt
	c0, c1 color.RGBA
}

func (g linear) ColorModel() color.Model { return color.RGBAModel }
func (g linear) Bounds() image.Rectangle {
	return image.Rect(-1e9, -1e9, 1e9, 1e9)
}
func (g linear) At(x, y int) color.Color {
	dx, dy := g.p1.x-g.p0.x, g.p1.y-g.p0.y
	l := dx*dx + dy*dy
	t := 0.0
	if l > 0 {
		t = ((float64(x)+0.5-g.p0.x)*dx + (float64(y)+0.5-g.p0.y)*dy) / l
	}
	t = math.Max(0, math.Min(1, t))
	m := func(a, b uint8) uint8 { return uint8(float64(a) + (float64(b)-float64(a))*t + 0.5) }
	return color.RGBA{m(g.c0.R, g.c1.R), m(g.c0.G, g.c1.G), m(g.c0.B, g.c1.B), m(g.c0.A, g.c1.A)}
}

// fillRect paints the whole of r with src.
func (c *canvas) fillRect(x, y, w, h float64, src image.Image) {
	p := &path{}
	p.moveTo(x, y)
	p.lineTo(x+w, y)
	p.lineTo(x+w, y+h)
	p.lineTo(x, y+h)
	p.close()
	c.fill(p, src, 1)
}
