package enrich

import (
	"context"
	"testing"

	"younithm/internal/identity"
	"younithm/internal/providers"
)

// Spotify holds Porter Robinson's single "Everything Goes On" and Lunity's
// cover of the same name on Lunity's own single; a compilation carries the
// cover too, under another track id.
func goesOn() *relFake {
	porter := []providers.Artist{{ProviderID: "sp-porter", Name: "Porter Robinson"}}
	lunity := []providers.Artist{{ProviderID: "sp-lunity", Name: "Lunity"}}
	tr := func(id string, artists []providers.Artist, album, albumTitle string) providers.Track {
		return providers.Track{Provider: providers.Spotify, ProviderID: id, Title: "Everything Goes On", DurationMs: 200000,
			Artists:  artists,
			Releases: []providers.ReleaseRef{{ProviderID: album, Title: albumTitle, Artists: artists}}}
	}
	original := tr("sp-ego", porter, "sp-single", "Everything Goes On")
	cover := tr("sp-cover", lunity, "sp-cover-single", "Everything Goes On")
	onComp := tr("sp-cover-comp", lunity, "sp-comp", "Covers")
	return &relFake{
		catalogFake: catalogFake{name: providers.Spotify, byID: map[string]providers.Track{
			"sp-ego": original, "sp-cover": cover, "sp-cover-comp": onComp}},
		tracklists: map[string][]providers.Track{
			"sp-single":       {original},
			"sp-cover-single": {cover},
			"sp-comp":         {onComp},
		},
	}
}

func (e *idEnv) albumOf(t *testing.T, rec int64) []int64 {
	t.Helper()
	rows, err := e.db.Query(`SELECT release_id FROM recording_release WHERE recording_id=? ORDER BY release_id`, rec)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		rows.Scan(&id)
		out = append(out, id)
	}
	return out
}

// The cover joined the original's single by title alone; the single's
// tracklist credits nobody of the cover's, so the cover moves, plays and all,
// to its own single.
func TestATrackOnAnotherArtistsAlbumOfTheSameTitleMoves(t *testing.T) {
	e := newIDEnv(t, goesOn(), offFake{providers.AppleMusic}, offFake{providers.MusicBrainz})
	orig, single := e.listen(t, identity.Input{Artist: "Porter Robinson", Title: "Everything Goes On", Album: "Everything Goes On",
		SpotifyTrackID: "sp-ego", Credits: []identity.Credit{{Name: "Porter Robinson"}}})
	e.run(t)
	cover, joined := e.listen(t, identity.Input{Artist: "Lunity", Title: "Everything Goes On", Album: "Everything Goes On",
		SpotifyTrackID: "sp-cover", Credits: []identity.Credit{{Name: "Lunity"}}})
	if joined != single || cover == orig {
		t.Fatalf("setup: cover on release %d, single is %d", joined, single)
	}
	exec(t, e.db, `INSERT INTO scrobble (played_at, recording_id, release_id, raw_artist, raw_title, raw_album) VALUES
	  ('2022-10-27T09:59:06Z', ?, ?, 'Lunity', 'Everything Goes On', 'Everything Goes On')`, cover, single)
	e.run(t)

	got := e.albumOf(t, cover)
	if len(got) != 1 || got[0] == single {
		t.Fatalf("cover is on releases %v; it should have left %d for its own", got, single)
	}
	if e.n(t, `SELECT COUNT(*) FROM external_link WHERE entity_type='release' AND entity_id=? AND provider='spotify' AND provider_id='sp-cover-single'`, got[0]) != 1 {
		t.Fatal("the cover's new album does not hold its single's id")
	}
	if e.n(t, `SELECT COUNT(*) FROM scrobble WHERE recording_id=? AND release_id=?`, cover, got[0]) != 1 {
		t.Fatal("the cover's play did not follow it")
	}
	if a := e.albumOf(t, orig); len(a) != 1 || a[0] != single {
		t.Fatalf("the original moved: %v", a)
	}
}

// A compilation whose tracklist credits the artist keeps the track, though
// the track the listen named sits on another of the artist's albums.
func TestATrackOnACompilationThatCreditsItsArtistStays(t *testing.T) {
	e := newIDEnv(t, goesOn(), offFake{providers.AppleMusic}, offFake{providers.MusicBrainz})
	rec, comp := e.listen(t, identity.Input{Artist: "Lunity", Title: "Everything Goes On", Album: "Covers",
		SpotifyTrackID: "sp-cover", Credits: []identity.Credit{{Name: "Lunity"}}})
	exec(t, e.db, `INSERT INTO external_link (entity_type, entity_id, provider, provider_id, match_method, status) VALUES ('release', ?, 'spotify', 'sp-comp', 'lookup', 'auto')`, comp)
	e.run(t)
	if a := e.albumOf(t, rec); len(a) == 0 || a[0] != comp {
		t.Fatalf("the track left the compilation: %v", a)
	}
}

// Nothing is proven while no tracklist can be read.
func TestAnUnreadableTracklistMovesNothing(t *testing.T) {
	f := goesOn()
	delete(f.tracklists, "sp-single")
	e := newIDEnv(t, f, offFake{providers.AppleMusic}, offFake{providers.MusicBrainz})
	e.listen(t, identity.Input{Artist: "Porter Robinson", Title: "Everything Goes On", Album: "Everything Goes On",
		SpotifyTrackID: "sp-ego", Credits: []identity.Credit{{Name: "Porter Robinson"}}})
	e.run(t)
	cover, single := e.listen(t, identity.Input{Artist: "Lunity", Title: "Everything Goes On", Album: "Everything Goes On",
		SpotifyTrackID: "sp-cover", Credits: []identity.Credit{{Name: "Lunity"}}})
	e.run(t)
	if a := e.albumOf(t, cover); len(a) == 0 || a[0] != single {
		t.Fatalf("moved without proof: %v", a)
	}
}

// A recording two catalogue answers disagree about stays where one of them
// puts it: another answer's album proves nothing against it.
func TestAnAlbumOneAnswerListsIsNotDisproven(t *testing.T) {
	f := goesOn()
	e := newIDEnv(t, f, offFake{providers.AppleMusic}, offFake{providers.MusicBrainz})
	rec, single := e.listen(t, identity.Input{Artist: "Porter Robinson", Title: "Everything Goes On", Album: "Everything Goes On",
		SpotifyTrackID: "sp-ego", Credits: []identity.Credit{{Name: "Porter Robinson"}}})
	e.run(t)
	// The same recording also holds the cover's id (a merge, a second listen).
	exec(t, e.db, `INSERT INTO external_link (entity_type, entity_id, provider, provider_id, match_method, status) VALUES ('recording', ?, 'spotify', 'sp-cover', 'submitted_id', 'auto')`, rec)
	if _, err := e.m.RequeueAll(context.Background()); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	found := false
	for _, a := range e.albumOf(t, rec) {
		found = found || a == single
	}
	if !found {
		t.Fatalf("the recording left the album its own answer lists: %v", e.albumOf(t, rec))
	}
}
