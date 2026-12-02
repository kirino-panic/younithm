package enrich

import (
	"context"
	"testing"
)

// Albums sharing a title are flagged unless their album artists or barcodes
// tell them apart; a missing artist or barcode tells nothing.
func TestFlagSameTitleAlbums(t *testing.T) {
	e := setup(t)
	exec(t, e.db, `INSERT INTO artist(id,name) VALUES (2,'Someone Else')`)
	exec(t, e.db, `INSERT INTO release(id,title) VALUES
	  (1,'Album'), (2,'album '), (3,'Album - EP'), (4,'Album'),
	  (10,'Other'), (11,'Other'),
	  (20,'Coded'), (21,'Coded'), (22,'Coded')`)
	exec(t, e.db, `INSERT INTO release_artist(release_id,artist_id) VALUES (1,1),(3,1),(4,2),(10,1),(11,2)`)
	exec(t, e.db, `INSERT INTO external_link(entity_type,entity_id,provider,provider_id,match_method,status) VALUES
	  ('release',20,'upc','111','lookup','auto'), ('release',21,'upc','222','lookup','auto'), ('release',22,'upc','111','lookup','auto')`)
	exec(t, e.db, `INSERT INTO merge_rejection(kind,entity_id,other_id) VALUES ('release',2,3)`)
	if _, err := e.m.flagSameTitleAlbums(context.Background()); err != nil {
		t.Fatal(err)
	}
	got := map[[2]int64]bool{}
	rows, err := e.db.Query(`SELECT entity_id, other_id FROM merge_candidate WHERE kind='release'`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var a, b int64
		rows.Scan(&a, &b)
		got[[2]int64{a, b}] = true
	}
	rows.Close()
	want := [][2]int64{{1, 2}, {1, 3}, {2, 4}, {20, 22}}
	for _, p := range want {
		if !got[p] {
			t.Errorf("pair %v not flagged", p)
		}
	}
	if len(got) != len(want) {
		t.Errorf("flagged %v, want only %v", got, want)
	}
	if n, _ := e.m.flagSameTitleAlbums(context.Background()); n != 0 {
		t.Errorf("second pass flagged %d more", n)
	}
}
