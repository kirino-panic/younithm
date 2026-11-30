package enrich

import (
	"context"
	"testing"
	"time"

	"younithm/internal/edit"
	"younithm/internal/identity"
	"younithm/internal/providers"
	"younithm/internal/providers/snapshot"
)

// A listen naming a second catalogue id for an album we have makes a new album;
// looking it up merges it when the barcode and title show it is the same one.
func TestAlbumFromAListenUnderASecondID(t *testing.T) {
	const day = "2019-07-18"
	cases := []struct {
		name   string
		new    providers.Album
		title  string
		merged bool
		flags  int
	}{
		{"same barcode, leading zero aside", providers.Album{UPC: "859759003943", Date: day, TotalTracks: 1}, "Knight Rider", true, 0},
		{"same barcode, another title", providers.Album{UPC: "859759003943", Date: day, TotalTracks: 1}, "Knight Rider (Deluxe)", false, 1},
		{"another barcode, same date and tracks", providers.Album{UPC: "4534530072085", Date: day, TotalTracks: 1}, "Knight Rider", false, 0},
		{"another edition", providers.Album{UPC: "199517578345", Date: day, TotalTracks: 3}, "Knight Rider", false, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.new.ProviderID, c.new.Title = "alb-new", c.title
			sp := &albumFake{catalogFake: &catalogFake{name: providers.Spotify}, albums: map[string]providers.Album{
				"alb-old": {ProviderID: "alb-old", Title: "Knight Rider", UPC: "0859759003943", Date: day, TotalTracks: 1},
				"alb-new": c.new,
			}}
			e := newIDEnv(t, sp)
			ed := &edit.Editor{DB: e.db}
			e.m = NewManager(e.db, e.m.matcher, snapshot.New(e.db), Options{Now: func() time.Time { return e.now },
				Merge: func(ctx context.Context, kind string, from, into int64) error {
					_, err := ed.Merge(ctx, "matching", kind, from, into)
					return err
				}})
			in := identity.Input{Artist: "USAO", Title: "Knight Rider", Album: "Knight Rider", SpotifyAlbumID: "alb-old",
				Credits: []identity.Credit{{Name: "USAO"}}}
			rec, old := e.listen(t, in)
			e.m.matchListenAlbums(context.Background())
			in.Album, in.SpotifyAlbumID = c.title, "alb-new"
			rec2, fresh := e.listen(t, in)
			if rec != rec2 || old == fresh {
				t.Fatalf("setup: recordings %d %d, releases %d %d", rec, rec2, old, fresh)
			}
			e.m.matchListenAlbums(context.Background())

			gone := e.n(t, `SELECT COUNT(*) FROM release WHERE id=?`, fresh) == 0
			if gone != c.merged {
				t.Fatalf("merged = %v, want %v", gone, c.merged)
			}
			if n := e.n(t, `SELECT COUNT(*) FROM merge_candidate WHERE kind='release'`); n != c.flags {
				t.Fatalf("flags = %d, want %d", n, c.flags)
			}
			// A later listen under the new id lands where this one did.
			want := fresh
			if c.merged {
				want = old
			}
			if _, again := e.listen(t, in); again != want {
				t.Fatalf("next listen on release %d, want %d", again, want)
			}
		})
	}
}
