package edit_test

import "testing"

// Merging two copies of a song removes the artist only the merged-away copy
// credited. Undo brings it back.
func TestMergeRemovesWhatItEmpties(t *testing.T) {
	e := newEnv(t)
	ana, meesh, joined := e.artist("Anamanaguchi"), e.artist("meesh"), e.artist("Anamanaguchi & meesh")
	kept, dupe := e.recording("Pop It", ana, meesh), e.recording("Pop It", joined)
	ep := e.release("Pop It - EP", "2014")
	e.onRelease(kept, ep, 1)
	e.scrobble("2024-01-01T10:00:00Z", "Anamanaguchi", "Pop It", "Pop It - EP", kept, ep)
	e.scrobble("2021-01-01T10:00:00Z", "Anamanaguchi & meesh", "Pop It", "", dupe, nil)
	start := e.snapshot()

	res, err := e.ed.Merge(ctx, "matching", "recording", dupe, kept)
	if err != nil {
		t.Fatal(err)
	}
	if e.count(`SELECT COUNT(*) FROM artist WHERE id=?`, joined) != 0 {
		t.Fatal("the merged copy's artist was left crediting nothing")
	}
	if e.count(`SELECT COUNT(*) FROM artist`) != 2 || e.count(`SELECT COUNT(*) FROM release WHERE id=?`, ep) != 1 {
		t.Fatal("something still in use was removed")
	}
	if _, err := e.ed.Undo(ctx, "a", res.EditID); err != nil {
		t.Fatal(err)
	}
	if got := e.snapshot(); got != start {
		t.Fatalf("undo differs:\n%s\nwant\n%s", got, start)
	}
}

// The sweep removes every empty track, album and artist, cascading, as one
// undoable edit. An artist a split rule names is in use.
func TestPruneEmptySweepsTheLibrary(t *testing.T) {
	e := newEnv(t)
	a, lone, ruled := e.artist("Played"), e.artist("Lone"), e.artist("Ruled")
	played := e.recording("Played", a)
	silent := e.recording("Never Played", lone) // its artist goes with it
	alb := e.release("Album", "2020")
	e.onRelease(silent, alb, 1) // emptied once the track goes
	e.release("Nothing", "2020")
	e.exec(`INSERT INTO artist_split(raw_string, position, artist_id) VALUES ('ruled & co', 0, ?)`, ruled)
	e.scrobble("2024-01-01T10:00:00Z", "Played", "Played", "", played, nil)
	start := e.snapshot()

	res, err := e.ed.PruneEmpty(ctx, "cleanup")
	if err != nil || res == nil {
		t.Fatalf("prune: %v, %v", res, err)
	}
	if e.count(`SELECT COUNT(*) FROM recording`) != 1 || e.count(`SELECT COUNT(*) FROM release`) != 0 {
		t.Fatal("empty tracks and albums kept")
	}
	if e.count(`SELECT COUNT(*) FROM artist WHERE id IN (?,?)`, a, ruled) != 2 || e.count(`SELECT COUNT(*) FROM artist WHERE id=?`, lone) != 0 {
		t.Fatal("wrong artists removed")
	}
	if again, err := e.ed.PruneEmpty(ctx, "cleanup"); err != nil || again != nil {
		t.Fatalf("second sweep found more: %v, %v", again, err)
	}
	if _, err := e.ed.Undo(ctx, "a", res.EditID); err != nil {
		t.Fatal(err)
	}
	if got := e.snapshot(); got != start {
		t.Fatalf("undo differs:\n%s\nwant\n%s", got, start)
	}
}

// An edit removes only what it empties: an entry that was already empty
// stays for the sweep.
func TestAnEditLeavesAlreadyEmptyEntriesAlone(t *testing.T) {
	e := newEnv(t)
	a := e.artist("A")
	rec := e.recording("Song", a)
	e.scrobble("2024-01-01T10:00:00Z", "A", "Song", "", rec, nil)
	empty := e.release("Empty", "2020")
	if _, err := e.ed.AddToRelease(ctx, "a", rec, empty, 1, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ed.RemoveFromRelease(ctx, "a", rec, empty); err != nil {
		t.Fatal(err)
	}
	// Removing the track emptied the album it had joined: it goes.
	if e.count(`SELECT COUNT(*) FROM release WHERE id=?`, empty) != 0 {
		t.Fatal("album emptied by the edit kept")
	}
	if e.count(`SELECT COUNT(*) FROM recording WHERE id=?`, rec) != 1 {
		t.Fatal("track still played was removed")
	}
}
