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

// Apple reissued the song: the id an old export holds is dead, and Apple's
// equivalents filter names the song that replaced it, credited to two artists.
const (
	appleDead  = "1516871518"
	appleNow   = "1657735343"
	appleNowEP = "1657735340" // the album the replacing song is on
)

func popIt() providers.Track {
	return providers.Track{Provider: providers.AppleMusic, ProviderID: appleNow, Title: "Pop It", DurationMs: 190000,
		ISRCs:    []string{"USA2P1451384"},
		Artists:  []providers.Artist{{ProviderID: "265024913", Name: "Anamanaguchi"}, {ProviderID: "1426911745", Name: "meesh"}},
		Releases: []providers.ReleaseRef{{ProviderID: appleNowEP, Title: "Pop It - EP"}}}
}

// standInFake is Apple's equivalents lookup: its answer stands in for the id
// asked about and may be another version.
type standInFake struct{ *tidFake }

func (standInFake) StandsIn() {}

func reissuedApple() standInFake {
	t := popIt()
	return standInFake{&tidFake{
		catalogFake: &catalogFake{name: providers.AppleMusic, byID: map[string]providers.Track{appleNow: t},
			byISRC: map[string]providers.Track{"USA2P1451384": t}},
		tids: map[string]providers.Track{appleDead: t},
	}}
}

// played records a play of the recording from the album it named.
func (e *idEnv) played(t *testing.T, rec, rel int64, album string) {
	t.Helper()
	exec(t, e.db, `INSERT INTO scrobble (played_at, recording_id, release_id, raw_artist, raw_title, raw_album)
VALUES ('2020-01-01T00:00:00Z', ?, ?, 'A', 'T', ?)`, rec, rel, album)
}

// albumHolds records that one of our albums is the catalogue's album id, as
// matching another of its tracks would have.
func (e *idEnv) albumHolds(t *testing.T, rel int64, provider, id string) {
	t.Helper()
	exec(t, e.db, `INSERT INTO external_link (entity_type, entity_id, provider, provider_id, match_method, status)
VALUES ('release', ?, ?, ?, 'lookup', 'auto')`, rel, provider, id)
}

func (e *idEnv) creditNames(t *testing.T, rec int64) []string {
	t.Helper()
	rows, err := e.db.Query(`SELECT a.name FROM recording_artist ra JOIN artist a ON a.id=ra.artist_id
WHERE ra.recording_id=? ORDER BY ra.position`, rec)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var n string
		rows.Scan(&n)
		out = append(out, n)
	}
	return out
}

func appleListen() identity.Input {
	return identity.Input{Artist: "Anamanaguchi & meesh", Title: "Pop It", Album: "Pop It", AppleSongID: appleDead,
		Credits: []identity.Credit{{Name: "Anamanaguchi & meesh"}}}
}

// The listen named a dead id, and the album it named is the replacing song's
// album: that song counts as the id the listen named, so its credits replace
// the artist string as written.
func TestADeadAppleIDFollowsItsEquivalent(t *testing.T) {
	ap := reissuedApple()
	e := newIDEnv(t, ap, offFake{providers.Spotify}, offFake{providers.MusicBrainz})
	rec, rel := e.listen(t, appleListen())
	e.played(t, rec, rel, "Pop It")
	e.albumHolds(t, rel, providers.AppleMusic, appleNowEP)
	e.run(t)

	if got := e.creditNames(t, rec); len(got) != 2 || got[0] != "Anamanaguchi" || got[1] != "meesh" {
		t.Fatalf("credits = %v, want Anamanaguchi, meesh", got)
	}
	if e.n(t, `SELECT COUNT(*) FROM artist WHERE name='Anamanaguchi & meesh'`) != 0 {
		t.Fatal("the joined artist string is still an artist")
	}
	if e.n(t, `SELECT COUNT(*) FROM external_link WHERE entity_type='recording' AND entity_id=? AND provider='apple' AND provider_id=? AND match_method='submitted_id'`, rec, appleNow) != 1 {
		t.Fatal("the replacing song id was not linked as the listen's own")
	}
	if e.n(t, `SELECT COUNT(*) FROM external_link WHERE entity_type='recording' AND entity_id=? AND provider='isrc' AND provider_id='USA2P1451384'`, rec) != 1 {
		t.Fatal("the replacing song's ISRC was not attached")
	}
	// The same listen still finds the recording.
	if again, _ := e.listen(t, appleListen()); again != rec {
		t.Fatal("the dead id no longer finds the recording")
	}
}

// The song is already here from a Spotify listen, which found the new Apple id
// by ISRC. Once the dead id resolves, the two are one song by ISRC and length
// and the Apple import's copy is merged into the older one.
func TestADeadAppleIDMergesIntoTheSongAlreadyHeld(t *testing.T) {
	ap := reissuedApple()
	sp := &catalogFake{name: providers.Spotify, byID: map[string]providers.Track{"sp-pop": {
		Provider: providers.Spotify, ProviderID: "sp-pop", Title: "Pop It", DurationMs: 190500, ISRCs: []string{"USA2P1451384"},
		Artists: []providers.Artist{{ProviderID: "spA", Name: "Anamanaguchi"}, {ProviderID: "spM", Name: "meesh"}}}}}
	e := newIDEnv(t, ap, sp, offFake{providers.MusicBrainz})
	ed := &edit.Editor{DB: e.db}
	e.m = NewManager(e.db, e.m.matcher, snapshot.New(e.db), Options{Now: func() time.Time { return e.now }, MaxAttempts: 3,
		Merge: func(ctx context.Context, kind string, from, into int64) error {
			_, err := ed.Merge(ctx, "matching", kind, from, into)
			return err
		}})

	kept, _ := e.listen(t, identity.Input{Artist: "Anamanaguchi", Title: "Pop It", SpotifyTrackID: "sp-pop",
		Credits: []identity.Credit{{Name: "Anamanaguchi"}}})
	e.run(t)
	if e.n(t, `SELECT COUNT(*) FROM external_link WHERE entity_type='recording' AND entity_id=? AND provider='apple' AND provider_id=?`, kept, appleNow) != 1 {
		t.Fatal("setup: the Spotify copy did not find the Apple song by ISRC")
	}

	// The Apple listen names the album the Spotify copy was put on, which holds
	// the replacing song's album id.
	in := appleListen()
	in.Album = "Pop It - EP"
	dupe, rel := e.listen(t, in)
	e.played(t, dupe, rel, in.Album)
	if dupe == kept {
		t.Fatal("setup: the Apple listen did not create its own recording")
	}
	e.run(t)

	if e.exists(t, dupe) || !e.exists(t, kept) {
		t.Fatalf("recording %d was not merged into %d", dupe, kept)
	}
	if e.n(t, `SELECT COUNT(*) FROM merge_candidate`) != 0 {
		t.Fatal("a flag was left behind")
	}
	if e.n(t, `SELECT COUNT(*) FROM artist WHERE name='Anamanaguchi & meesh'`) != 0 {
		t.Fatal("the merged copy's joined artist was left behind")
	}
	if again, _ := e.listen(t, in); again != kept {
		t.Fatalf("the dead id now finds %d, want %d", again, kept)
	}
}

// An artist only the merged-away copy credited goes with it, verified or not:
// it credits nothing any more.
func TestAMergeDropsTheArtistsItLeavesUncredited(t *testing.T) {
	e := newIDEnv(t)
	ed := &edit.Editor{DB: e.db}
	e.m = NewManager(e.db, e.m.matcher, snapshot.New(e.db), Options{Now: func() time.Time { return e.now }, MaxAttempts: 3,
		Merge: func(ctx context.Context, kind string, from, into int64) error {
			_, err := ed.Merge(ctx, "matching", kind, from, into)
			return err
		}})
	kept, _ := e.listen(t, identity.Input{Artist: "Anamanaguchi", Title: "Kei", SpotifyTrackID: "sp-kei", Credits: []identity.Credit{{Name: "Anamanaguchi"}}})
	dupe, _ := e.listen(t, identity.Input{Artist: "Anamanaguchi & Pochi", Title: "Kei", AppleSongID: "ap-kei",
		Credits: []identity.Credit{{Name: "Anamanaguchi & Pochi"}, {Name: "Vouched"}}})
	exec(t, e.db, `UPDATE artist SET verified=1 WHERE name='Vouched'`)
	for _, x := range []struct{ prov, id string }{{providers.Spotify, "sp-kei"}, {providers.AppleMusic, "ap-kei"}} {
		raw := `{"Provider":"` + x.prov + `","ProviderID":"` + x.id + `","DurationMs":200000,"ISRCs":["US3R42055001"]}`
		if err := snapshot.New(e.db).Put(context.Background(), x.prov, x.id, snapshot.KindRecording, []byte(raw), 0); err != nil {
			t.Fatal(err)
		}
	}
	exec(t, e.db, `INSERT INTO merge_candidate(kind,entity_id,other_id,reason) VALUES ('recording',?,?,'same ISRC')`, kept, dupe)

	e.m.autoMerge(context.Background())

	if e.exists(t, dupe) {
		t.Fatal("setup: not merged")
	}
	if e.n(t, `SELECT COUNT(*) FROM artist WHERE name='Anamanaguchi & Pochi'`) != 0 {
		t.Fatal("the merged copy's artist was left crediting nothing")
	}
	if e.n(t, `SELECT COUNT(*) FROM artist WHERE name='Vouched'`) != 0 {
		t.Fatal("an emptied verified artist was kept")
	}
}

// Apple's equivalents can answer with another version of the song: the dead
// id's plays are on the "赤い罠(who loves it?) / ADAMAS - EP" single, and Apple
// names "ADAMAS (LEO-NiNE Version)" on another album. No album the listen
// named is that answer's album, so it is not taken: its ISRC, album, length
// and credits stay off the track, and the id stays unresolved.
func TestAnEquivalentOnAnAlbumTheListenDidNotNameIsNotTaken(t *testing.T) {
	const dead, now, leoNine, theEP = "1444841039", "1529543506", "1529543131", "1444840791"
	leo := providers.Track{Provider: providers.AppleMusic, ProviderID: now, Title: "ADAMAS (LEO-NiNE Version)", DurationMs: 223680,
		ISRCs:    []string{"JPU902002147"},
		Artists:  []providers.Artist{{ProviderID: "573943518", Name: "LiSA"}},
		Releases: []providers.ReleaseRef{{ProviderID: leoNine, Title: "LEO-NiNE"}}}
	ap := standInFake{&tidFake{catalogFake: &catalogFake{name: providers.AppleMusic, byID: map[string]providers.Track{now: leo}},
		tids: map[string]providers.Track{dead: leo}}}
	e := newIDEnv(t, ap, offFake{providers.Spotify}, offFake{providers.MusicBrainz})
	in := identity.Input{Artist: "LiSA & Someone", Title: "ADAMAS", Album: "赤い罠(who loves it?) / ADAMAS - EP", AppleSongID: dead,
		Credits: []identity.Credit{{Name: "LiSA & Someone"}}}
	rec, rel := e.listen(t, in)
	e.played(t, rec, rel, in.Album)
	e.albumHolds(t, rel, providers.AppleMusic, theEP) // the single, matched through another of its tracks
	e.run(t)

	if ap.lookups != 1 {
		t.Fatalf("equivalents asked %d times, want 1", ap.lookups)
	}
	if n := e.n(t, `SELECT COUNT(*) FROM external_link WHERE entity_type='recording' AND entity_id=? AND provider='isrc'`, rec); n != 0 {
		t.Fatalf("%d ISRC links from another version", n)
	}
	if n := e.n(t, `SELECT COUNT(*) FROM external_link WHERE entity_type='recording' AND provider='apple' AND provider_id=?`, now); n != 0 {
		t.Fatal("another version's song id was linked as the listen's own")
	}
	if n := e.n(t, `SELECT COUNT(*) FROM external_link WHERE entity_type='release' AND provider='apple' AND provider_id=?`, leoNine); n != 0 {
		t.Fatal("another version's album was attached")
	}
	if n := e.n(t, `SELECT COUNT(*) FROM recording_release WHERE recording_id=?`, rec); n != 1 {
		t.Fatalf("track is on %d albums, want only the one its plays named", n)
	}
	if n := e.n(t, `SELECT COUNT(*) FROM recording WHERE id=? AND COALESCE(duration_ms, 0) <> 0`, rec); n != 0 {
		t.Fatal("another version's length was stored")
	}
	if got := e.creditNames(t, rec); len(got) != 1 || got[0] != "LiSA & Someone" {
		t.Fatalf("credits = %v, want the artist string as written", got)
	}
	// The merge proof and the split read resolved answers from the cache: an
	// answer not taken is not among them.
	if n := e.n(t, `SELECT COUNT(*) FROM provider_snapshot WHERE provider='apple.track' AND provider_id=? AND status='ok'`, dead); n != 0 {
		t.Fatal("the answer not taken was cached as the id's resolved song")
	}

	// Once the album the plays named is proven to be the answer's album, the
	// cached answer counts with no new request.
	e.albumHolds(t, rel, providers.AppleMusic, leoNine)
	if err := e.m.Requeue(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if ap.lookups != 1 {
		t.Fatalf("equivalents asked %d times, want the cached answer", ap.lookups)
	}
	if n := e.n(t, `SELECT COUNT(*) FROM external_link WHERE entity_type='recording' AND entity_id=? AND provider='isrc' AND provider_id='JPU902002147'`, rec); n != 1 {
		t.Fatal("the proven answer's ISRC was not attached")
	}
}
