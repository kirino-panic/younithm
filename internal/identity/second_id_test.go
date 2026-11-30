package identity

import (
	"context"
	"path/filepath"
	"testing"

	"younithm/internal/db"
)

// A listen naming a second Spotify id for an album we have joins it when the
// saved answer for that id shows its barcode and title, and only then.
func TestSecondAlbumIDWithASavedBarcode(t *testing.T) {
	cases := []struct {
		name, answer, title string
		same                bool
	}{
		{"same barcode, leading zero aside", `{"UPC":"859759003943"}`, "Knight Rider", true},
		{"another barcode", `{"UPC":"4534530072085"}`, "Knight Rider", false},
		{"another title", `{"UPC":"859759003943"}`, "Knight Rider (Deluxe)", false},
		{"nothing saved", "", "Knight Rider", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx := context.Background()
			d, err := db.Open(filepath.Join(t.TempDir(), "cfg"))
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			if err := db.Migrate(d); err != nil {
				t.Fatal(err)
			}
			in := Input{Artist: "USAO", Title: "Knight Rider", Album: "Knight Rider", SpotifyAlbumID: "old",
				Credits: []Credit{{Name: "USAO"}}}
			_, old, err := (&Resolver{}).Resolve(ctx, d, in)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.Exec(`INSERT INTO external_link (entity_type, entity_id, provider, provider_id, match_method, status)
				VALUES ('release', ?, 'upc', '0859759003943', 'lookup', 'auto')`, old); err != nil {
				t.Fatal(err)
			}
			if c.answer != "" {
				if _, err := d.Exec(`INSERT INTO provider_snapshot (provider, provider_id, kind, fetched_at, raw_json, status)
					VALUES ('spotify', 'new', 'release', '2026-01-01T00:00:00.000Z', ?, 'ok')`, c.answer); err != nil {
					t.Fatal(err)
				}
			}
			in.Album, in.SpotifyAlbumID = c.title, "new"
			_, got, err := (&Resolver{}).Resolve(ctx, d, in)
			if err != nil {
				t.Fatal(err)
			}
			if (got == old) != c.same {
				t.Fatalf("release %d, first %d, want same = %v", got, old, c.same)
			}
			var owner int64
			if err := d.QueryRow(`SELECT entity_id FROM external_link WHERE entity_type='release' AND provider_id='new'`).Scan(&owner); err != nil || owner != got {
				t.Fatalf("new id is on %d (%v), want %d", owner, err, got)
			}
		})
	}
}
