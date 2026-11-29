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
	appleDead = "1516871518"
	appleNow  = "1657735343"
)

func popIt() providers.Track {
	return providers.Track{Provider: providers.AppleMusic, ProviderID: appleNow, Title: "Pop It", DurationMs: 190000,
		ISRCs:   []string{"USA2P1451384"},
		Artists: []providers.Artist{{ProviderID: "265024913", Name: "Anamanaguchi"}, {ProviderID: "1426911745", Name: "meesh"}}}
}

func reissuedApple() *tidFake {
	t := popIt()
	return &tidFake{
		catalogFake: &catalogFake{name: providers.AppleMusic, byID: map[string]providers.Track{appleNow: t},
			byISRC: map[string]providers.Track{"USA2P1451384": t}},
		tids: map[string]providers.Track{appleDead: t},
	}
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
	return identity.Input{Artist: "Anamanaguchi & meesh", Title: "Pop It", AppleSongID: appleDead,
		Credits: []identity.Credit{{Name: "Anamanaguchi & meesh"}}}
}

// The listen named a dead id: the song that replaced it counts as the id the
// listen named, so its credits replace the artist string as written.
func TestADeadAppleIDFollowsItsEquivalent(t *testing.T) {
	ap := reissuedApple()
	e := newIDEnv(t, ap, offFake{providers.Spotify}, offFake{providers.MusicBrainz})
	rec, _ := e.listen(t, appleListen())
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

	dupe, _ := e.listen(t, appleListen())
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
	if again, _ := e.listen(t, appleListen()); again != kept {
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
