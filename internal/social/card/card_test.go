package card

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func sample() Recap {
	var r Recap
	r.Period, r.From, r.To = "month", "2026-11-01", "2026-11-30"
	r.Totals.Plays, r.Totals.ListenedMs = 1234, 4_567_000_00
	a := func(s string) *string { return &s }
	id := int64(7)
	r.Top.Artists = []Item{{Name: "Kero Kero Bonito", Plays: 120, ID: &id, Image: "art"}, {Name: "宇多田ヒカル", Plays: 99}, {Name: "A name long enough that it has to be cut short somewhere", Plays: 1}}
	r.Top.Tracks = []Item{{Name: "Flamingo", Artist: a("Kero Kero Bonito"), Plays: 40}, {Name: "First Love", Artist: a("宇多田ヒカル"), Plays: 30}}
	r.Top.Albums = []Item{{Name: "Bonito Generation", Artist: a("Kero Kero Bonito"), Plays: 80, Image: "art"}}
	return r
}

func TestDrawAll(t *testing.T) {
	r := sample()
	load := func(src string) image.Image {
		img := image.NewRGBA(image.Rect(0, 0, 300, 200))
		for y := 0; y < 200; y++ {
			for x := 0; x < 300; x++ {
				img.Set(x, y, color.RGBA{uint8(x), uint8(y), 160, 255})
			}
		}
		return img
	}
	out := os.Getenv("CARD_OUT")
	for _, v := range Variants(r) {
		img := Draw(v, r, Opts{Name: "Uni", Avatar: "art", Link: "music.example.com", Period: "November 2026"}, load)
		if img.Bounds().Dx() != W || img.Bounds().Dy() != H {
			t.Fatalf("%s: size %v", v, img.Bounds())
		}
		if out != "" {
			f, _ := os.Create(filepath.Join(out, string(v)+".png"))
			png.Encode(f, img)
			f.Close()
		}
	}
	if Alt(Overview, r, "November 2026") == "" {
		t.Fatal("no alt")
	}
}

func TestFmtNum(t *testing.T) {
	for in, want := range map[float64]string{0: "0", 999: "999", 1000: "1,000", 1234567: "1,234,567", 7611.6: "7,612"} {
		if got := FmtNum(in); got != want {
			t.Errorf("FmtNum(%v) = %q, want %q", in, got, want)
		}
	}
}

func TestArtForLeavesListsAlone(t *testing.T) {
	r := sample()
	artFor(Overview, r)
	if r.Top.Artists[1].Name != "宇多田ヒカル" {
		t.Fatalf("artists changed: %v", r.Top.Artists[1].Name)
	}
}

func TestDrawGrids(t *testing.T) {
	r := sample()
	for i := 0; i < 20; i++ {
		r.Top.Albums = append(r.Top.Albums, Item{Name: "Album " + string(rune('A'+i)), Plays: int64(30 - i)})
	}
	out := os.Getenv("CARD_OUT")
	for _, g := range []Grid{{"albums", 3, "none"}, {"albums", 4, "tiles"}, {"artists", 5, "list"}} {
		img := DrawGrid(r, Opts{Name: "Uni", Link: "music.example.com", Period: "November 2026"}, g, nil)
		w, h := GridSize(g)
		if img.Bounds().Dx() != w || img.Bounds().Dy() != h {
			t.Fatalf("%v: %v", g, img.Bounds())
		}
		if out != "" {
			f, _ := os.Create(filepath.Join(out, "grid-"+g.Kind+"-"+g.Captions+".png"))
			png.Encode(f, img)
			f.Close()
		}
	}
	if items, kind := GridItems(Recap{}, DefaultGrid); items != nil || kind != "" {
		t.Fatal("empty recap has grid items")
	}
	var r2 Recap
	r2.Top.Artists = []Item{{Name: "X", Plays: 1}}
	if _, kind := GridItems(r2, DefaultGrid); kind != "artists" {
		t.Fatalf("no fallback to artists: %q", kind)
	}
}
