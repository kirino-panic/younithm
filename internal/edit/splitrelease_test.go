package edit_test

import (
	"testing"

	"younithm/internal/edit"
)

// Two versions of ヒビカセ, one per sister album, were joined by name. Splitting
// the Giga album's version off moves that album, its plays, the Apple id whose
// answer lists that album, the ISRC only that answer carries and the alias
// only its plays used. Later listens find the new track; undo restores all.
func TestSplitOffReleaseSeparatesASisterAlbumsVersion(t *testing.T) {
	e := newEnv(t)
	reol, giga := e.artist("Reol"), e.artist("Giga")
	rec := e.recording("ヒビカセ", reol, giga)
	minus, plus := e.release("No title-", "2016"), e.release("No title+", "2014")
	e.exec(`INSERT INTO release_artist(release_id, artist_id, position) VALUES (?,?,0),(?,?,0)`, minus, reol, plus, giga)
	e.onRelease(rec, minus, 1)
	e.onRelease(rec, plus, 0)
	e.scrobble("2024-01-01T10:00:00Z", "Reol", "ヒビカセ", "No title-", rec, minus)
	e.scrobble("2024-01-02T10:00:00Z", "Reol", "ヒビカセ", "No title-", rec, minus)
	g := e.scrobble("2025-01-01T10:00:00Z", "Giga", "ヒビカセ", "No title+", rec, plus)
	e.exec(`INSERT INTO alias(kind, raw_string, entity_id) VALUES ('recording', ?, ?), ('recording', ?, ?)`,
		edit.RecordingKey("Reol", "ヒビカセ"), rec, edit.RecordingKey("Giga", "ヒビカセ"), rec)
	e.exec(`INSERT INTO external_link(entity_type, entity_id, provider, provider_id, match_method) VALUES
		('release', ?, 'apple', 'alb-minus', 'lookup'), ('release', ?, 'apple', 'alb-plus', 'lookup'),
		('recording', ?, 'apple', 'song-minus', 'submitted_id'), ('recording', ?, 'apple', 'song-plus', 'submitted_id'),
		('recording', ?, 'isrc', 'ISRC-MINUS', 'lookup'), ('recording', ?, 'isrc', 'ISRC-PLUS', 'lookup')`,
		minus, plus, rec, rec, rec, rec)
	e.exec(`INSERT INTO provider_snapshot(provider, provider_id, kind, fetched_at, raw_json) VALUES
		('apple', 'song-minus', 'recording', '2026-01-01', '{"ISRCs":["ISRC-MINUS"],"Releases":[{"ProviderID":"alb-minus"}]}'),
		('apple', 'song-plus', 'recording', '2026-01-01', '{"ISRCs":["ISRC-PLUS"],"Releases":[{"ProviderID":"alb-plus"}]}')`)
	start := e.snapshot()

	res, err := e.ed.SplitOffRelease(ctx, "a", rec, plus, nil)
	if err != nil {
		t.Fatal(err)
	}
	var split int64 = int64(e.count(`SELECT recording_id FROM scrobble WHERE id=?`, g))
	if split == rec {
		t.Fatal("the Giga play stayed")
	}
	if e.count(`SELECT COUNT(*) FROM recording_artist WHERE recording_id=? AND artist_id=?`, split, giga) != 1 ||
		e.count(`SELECT COUNT(*) FROM recording_artist WHERE recording_id=?`, split) != 1 {
		t.Fatal("the new track should credit the album's artist")
	}
	if e.count(`SELECT COUNT(*) FROM recording_release WHERE recording_id=? AND release_id=? AND is_primary=1`, split, plus) != 1 ||
		e.count(`SELECT COUNT(*) FROM recording_release WHERE recording_id=?`, rec) != 1 {
		t.Fatal("the album did not move")
	}
	if e.count(`SELECT COUNT(*) FROM external_link WHERE entity_type='recording' AND entity_id=? AND provider_id IN ('song-plus','ISRC-PLUS')`, split) != 2 ||
		e.count(`SELECT COUNT(*) FROM external_link WHERE entity_type='recording' AND entity_id=?`, rec) != 2 {
		t.Fatal("the album's ids did not move, or others did")
	}
	if got, _ := e.resolve(t, "Giga", "ヒビカセ", ""); got != split {
		t.Fatalf("a later Giga listen went to %d, want %d", got, split)
	}
	if got, _ := e.resolve(t, "Reol", "ヒビカセ", ""); got != rec {
		t.Fatalf("a later Reol listen went to %d, want %d", got, rec)
	}
	if _, err := e.ed.Undo(ctx, "a", res.EditID); err != nil {
		t.Fatal(err)
	}
	if got := e.snapshot(); got != start {
		t.Fatalf("undo differs:\n%s\nwant\n%s", got, start)
	}
}

// The primary album moving hands the original another; a track with one
// album and no other plays has nothing to split from.
func TestSplitOffReleasePrimaryAndRefusals(t *testing.T) {
	e := newEnv(t)
	a := e.artist("A")
	rec := e.recording("Song", a)
	one, two := e.release("One", "2020"), e.release("Two", "2021")
	e.onRelease(rec, one, 1)
	e.onRelease(rec, two, 0)
	e.scrobble("2024-01-01T10:00:00Z", "A", "Song", "One", rec, one)
	e.scrobble("2024-01-02T10:00:00Z", "A", "Song", "Two", rec, two)
	if _, err := e.ed.SplitOffRelease(ctx, "a", rec, one, []edit.CreditIn{{Name: "B"}}); err != nil {
		t.Fatal(err)
	}
	if e.count(`SELECT is_primary FROM recording_release WHERE recording_id=? AND release_id=?`, rec, two) != 1 {
		t.Fatal("the original lost its primary album")
	}
	if e.count(`SELECT COUNT(*) FROM recording r JOIN recording_artist ra ON ra.recording_id=r.id JOIN artist x ON x.id=ra.artist_id
		WHERE x.name='B' AND r.title='Song'`) != 1 {
		t.Fatal("given artists not used")
	}
	if _, err := e.ed.SplitOffRelease(ctx, "a", rec, two, nil); err == nil {
		t.Fatal("split a track from its only album")
	}
	if _, err := e.ed.SplitOffRelease(ctx, "a", rec, one, nil); err == nil {
		t.Fatal("split from an album the track is not on")
	}
}

// An album with none of the track's plays is not split off: the new track
// would be empty and deleted with the ids it took.
func TestSplitOffReleaseRefusesAnAlbumWithoutPlays(t *testing.T) {
	e := newEnv(t)
	a := e.artist("A")
	rec := e.recording("Song", a)
	played, other := e.release("Played", "2020"), e.release("Other", "2021")
	e.onRelease(rec, played, 1)
	e.onRelease(rec, other, 0)
	e.scrobble("2024-01-01T10:00:00Z", "A", "Song", "Played", rec, played)
	if _, err := e.ed.SplitOffRelease(ctx, "a", rec, other, nil); err == nil {
		t.Fatal("split off an album with no plays")
	}
}
