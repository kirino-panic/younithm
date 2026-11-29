package edit_test

import "testing"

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
