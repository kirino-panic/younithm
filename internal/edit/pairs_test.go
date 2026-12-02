package edit_test

import (
	"testing"

	"younithm/internal/edit"
)

// Keeping a pair apart drops its flag, and no later flag of the pair sticks;
// undo brings the flag back and lets the pair be flagged again. Merging one
// into the other drops the flags naming it.
func TestKeepApartAndMergeClearFlags(t *testing.T) {
	e := newEnv(t)
	a := e.artist("A")
	r1, r2, r3 := e.recording("Song", a), e.recording("Song", a), e.recording("Song", a)
	e.exec(`INSERT INTO merge_candidate(kind, entity_id, other_id, reason) VALUES ('recording', ?, ?, 'name match, another id'), ('recording', ?, ?, 'same ISRC')`, r1, r2, r1, r3)
	start := e.snapshot()
	res, err := e.ed.KeepApart(ctx, "a", "recording", r2, r1)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(`INSERT INTO merge_candidate(kind, entity_id, other_id, reason) VALUES ('recording', ?, ?, 'same ISRC')`, r1, r2)
	if e.count(`SELECT COUNT(*) FROM merge_candidate WHERE entity_id=? AND other_id=?`, r1, r2) != 0 {
		t.Fatal("a kept-apart pair was flagged again")
	}
	if _, err := e.ed.Undo(ctx, "a", res.EditID); err != nil {
		t.Fatal(err)
	}
	if got := e.snapshot(); got != start {
		t.Fatalf("undo differs:\n%s\nwant\n%s", got, start)
	}
	if e.count(`SELECT COUNT(*) FROM merge_candidate WHERE entity_id=? AND other_id=?`, r1, r2) != 1 {
		t.Fatal("undo did not bring the flag back")
	}
	if _, err := e.ed.Merge(ctx, "a", "recording", r3, r1); err != nil {
		t.Fatal(err)
	}
	if e.count(`SELECT COUNT(*) FROM merge_candidate WHERE entity_id=? OR other_id=?`, r3, r3) != 0 {
		t.Fatal("a merged-away track kept its flags")
	}
}

// Flagged album pairs are listed beside track pairs, oldest flag first, and
// a merge of one album into the other drops the pair.
func TestReviewPairsListsAlbums(t *testing.T) {
	e := newEnv(t)
	a := e.artist("A")
	r1, r2 := e.recording("Song", a), e.recording("Song", a)
	l1, l2 := e.release("Album", "2020-01-01"), e.release("Album", "")
	e.onRelease(r1, l1, 1)
	e.onRelease(r2, l2, 1)
	e.exec(`INSERT INTO release_artist(release_id, artist_id) VALUES (?, ?)`, l1, a)
	e.exec(`INSERT INTO merge_candidate(kind, entity_id, other_id, reason) VALUES ('release', ?, ?, 'same title'), ('recording', ?, ?, 'same ISRC')`, l1, l2, r1, r2)
	ps, err := edit.ReviewPairs(ctx, e.db, 0, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 2 || ps[0].Kind != "release" || ps[1].Kind != "recording" {
		t.Fatalf("pairs = %+v", ps)
	}
	if p := ps[0]; p.A.Artists != "A" || p.B.Artists != "" || p.A.Tracks != 1 || p.A.Date != "2020-01-01" {
		t.Fatalf("album pair = %+v", p)
	}
	if n, _ := edit.CountReviewPairs(ctx, e.db); n != 2 {
		t.Fatalf("count = %d", n)
	}
	if _, err := e.ed.Merge(ctx, "a", "release", l2, l1); err != nil {
		t.Fatal(err)
	}
	if n, _ := edit.CountReviewPairs(ctx, e.db); n != 1 {
		t.Fatalf("count after merge = %d", n)
	}
}
