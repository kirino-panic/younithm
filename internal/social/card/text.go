package card

import (
	"embed"
	"image"
	"image/color"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"

	"golang.org/x/image/font"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// Inter at the five weights the cards use (static instances: Go reads no
// variable fonts), embedded so cards look the same everywhere.
//
//go:embed fonts/*.ttf
var interFS embed.FS

var interFiles = map[int]string{
	400: "Inter-Regular.ttf", 500: "Inter-Medium.ttf", 600: "Inter-SemiBold.ttf",
	700: "Inter-Bold.ttf", 800: "Inter-ExtraBold.ttf",
}

// FontDirs are searched, once, for fonts covering what Inter doesn't
// (Japanese, Chinese, Korean, Arabic …). Text no font covers is left out.
var FontDirs = []string{"/usr/share/fonts", "/usr/local/share/fonts", "/System/Library/Fonts", "/Library/Fonts"}

type fonts struct {
	inter    map[int]*sfnt.Font
	fallback []*sfnt.Font
	faces    map[faceKey]font.Face
	mu       sync.Mutex
}

type faceKey struct {
	f    *sfnt.Font
	size float64
}

var (
	shared     *fonts
	sharedOnce sync.Once
)

func loadFonts() *fonts {
	sharedOnce.Do(func() {
		f := &fonts{inter: map[int]*sfnt.Font{}, faces: map[faceKey]font.Face{}}
		for w, name := range interFiles {
			b, err := interFS.ReadFile("fonts/" + name)
			if err != nil {
				panic("card: " + err.Error())
			}
			ft, err := opentype.Parse(b)
			if err != nil {
				panic("card: " + name + ": " + err.Error())
			}
			f.inter[w] = ft
		}
		f.fallback = scanFallbacks(FontDirs)
		shared = f
	})
	return shared
}

// AddFontDir adds a directory searched for fallback fonts. Call it before
// the first card is drawn.
func AddFontDir(dir string) { FontDirs = append([]string{dir}, FontDirs...) }

func scanFallbacks(dirs []string) []*sfnt.Font {
	var out []*sfnt.Font
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(p))
			if ext != ".ttf" && ext != ".otf" && ext != ".ttc" && ext != ".otc" {
				return nil
			}
			// Colour emoji are bitmaps, which Go can't draw.
			if strings.Contains(strings.ToLower(filepath.Base(p)), "emoji") {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return nil
			}
			if ext == ".ttc" || ext == ".otc" {
				c, err := opentype.ParseCollection(b)
				if err != nil {
					return nil
				}
				if n := c.NumFonts(); n > 0 {
					if ft, err := c.Font(0); err == nil {
						out = append(out, ft)
					}
				}
				return nil
			}
			if ft, err := opentype.Parse(b); err == nil {
				out = append(out, ft)
			}
			return nil
		})
	}
	if len(out) > 0 {
		log.Printf("card: %d fallback fonts", len(out))
	}
	return out
}

func (f *fonts) face(ft *sfnt.Font, size float64) font.Face {
	f.mu.Lock()
	defer f.mu.Unlock()
	k := faceKey{ft, size}
	if fc, ok := f.faces[k]; ok {
		return fc
	}
	fc, err := opentype.NewFace(ft, &opentype.FaceOptions{Size: size, DPI: 72, Hinting: font.HintingNone})
	if err != nil {
		panic("card: " + err.Error())
	}
	f.faces[k] = fc
	return fc
}

var missingOnce sync.Once

var glyphBuf sfnt.Buffer
var glyphMu sync.Mutex

func has(ft *sfnt.Font, r rune) bool {
	glyphMu.Lock()
	defer glyphMu.Unlock()
	i, err := ft.GlyphIndex(&glyphBuf, r)
	return err == nil && i != 0
}

// run is text set in one font.
type run struct {
	s  string
	ft *sfnt.Font
}

// runs splits s by the font that draws each character: Inter at weight w
// when it can, else the first fallback that can. Marks and joiners stay with
// the character before them; text no font has is dropped.
func (f *fonts) runs(s string, w int) []run {
	inter := f.inter[weight(w)]
	var out []run
	var cur *sfnt.Font
	var b strings.Builder
	flush := func() {
		if b.Len() > 0 && cur != nil {
			out = append(out, run{b.String(), cur})
		}
		b.Reset()
	}
	for _, r := range s {
		if r == '⁨' || r == '⁩' {
			continue
		}
		if cur != nil && attaches(r) {
			b.WriteRune(r)
			continue
		}
		var pick *sfnt.Font
		if has(inter, r) || unicode.IsSpace(r) {
			pick = inter
		} else {
			for _, fb := range f.fallback {
				if has(fb, r) {
					pick = fb
					break
				}
			}
		}
		if pick == nil {
			missingOnce.Do(func() {
				log.Printf("card: no font has U+%04X; put fonts covering it in the config folder's fonts directory", r)
			})
			continue
		}
		if pick != cur {
			flush()
			cur = pick
		}
		b.WriteRune(r)
	}
	flush()
	return out
}

// attaches reports whether r belongs to the character before it.
func attaches(r rune) bool {
	return unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || r == '‍' ||
		(r >= 0xfe00 && r <= 0xfe0f) || (r >= 0x1f3fb && r <= 0x1f3ff)
}

func weight(w int) int {
	switch {
	case w <= 400:
		return 400
	case w <= 500:
		return 500
	case w <= 600:
		return 600
	case w <= 700:
		return 700
	}
	return 800
}

// measure is s's width in pixels at size and weight.
func (f *fonts) measure(s string, size float64, w int) float64 {
	var total fixed.Int26_6
	for _, r := range f.runs(s, w) {
		total += font.MeasureString(f.face(r.ft, size), r.s)
	}
	return float64(total) / 64
}

// drawText draws s with its baseline starting at (x, y).
func (f *fonts) drawText(dst *image.RGBA, s string, x, y, size float64, w int, col color.NRGBA) {
	d := font.Drawer{Dst: dst, Src: image.NewUniform(col)}
	d.Dot = fixed.Point26_6{X: fixed.Int26_6(x * 64), Y: fixed.Int26_6(y * 64)}
	for _, r := range f.runs(s, w) {
		d.Face = f.face(r.ft, size)
		d.DrawString(r.s)
	}
}

// graphemes splits s into what readers see as characters, near enough:
// marks, joiners, variation selectors and skin tones stay with the
// character before them, and a joiner pulls in the next one.
func graphemes(s string) []string {
	var out []string
	join := false
	for _, r := range s {
		if len(out) > 0 && (attaches(r) || join) {
			out[len(out)-1] += string(r)
			join = r == '‍'
			continue
		}
		out = append(out, string(r))
		join = false
	}
	return out
}
