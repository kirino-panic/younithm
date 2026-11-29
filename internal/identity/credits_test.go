package identity

import (
	"testing"
)

func appleCreditsListen(t *testing.T) Input {
	t.Helper()
	raw := lb(t, map[string]any{
		"artist_name": "Artist A & Artist B", "track_name": "Song", "release_name": "Album",
		"additional_info": map[string]any{
			"origin_url": "https://music.apple.com/us/album/album/1111?i=2222",
			"artist_credits": []map[string]any{
				{"name": "Artist A", "apple_id": "101", "join_phrase": " & "},
				{"name": "Artist B", "apple_id": "202"},
			},
			"release_artist_credits": []map[string]any{{"name": "Artist A", "apple_id": "101"}},
			// The ListenBrainz fields are still sent for other servers; the
			// explicit list wins over them.
			"artist_names": []string{"Artist A & Artist B"},
			"artist_mbids": []string{"m-should-not-pair"},
		},
	})
	return FromBasics(raw, Basics{Artist: "Artist A & Artist B", Title: "Song", Album: "Album",
		ArtistMBIDs: []string{"m-should-not-pair"}})
}

func TestExplicitArtistCreditsWinAndPairByEntry(t *testing.T) {
	in := appleCreditsListen(t)
	if !in.CreditsExplicit || len(in.Credits) != 2 {
		t.Fatalf("credits: %+v", in.Credits)
	}
	a, b := in.Credits[0], in.Credits[1]
	if a.Name != "Artist A" || a.AppleID != "101" || a.JoinPhrase != " & " || a.MBID != "" {
		t.Fatalf("first credit: %+v", a)
	}
	if b.Name != "Artist B" || b.AppleID != "202" || b.MBID != "" {
		t.Fatalf("second credit: %+v", b)
	}
	if len(in.AlbumArtists) != 1 || in.AlbumArtists[0].AppleID != "101" {
		t.Fatalf("album artists: %+v", in.AlbumArtists)
	}
}

func TestExplicitArtistCreditsResolveToVerifiedArtists(t *testing.T) {
	d := setup(t)
	in := appleCreditsListen(t)
	rec, rel, rep := resolve(t, d, in)
	if rec == 0 || rel == 0 || rep.ArtistsCreated != 2 {
		t.Fatalf("rec=%d rel=%d rep=%+v", rec, rel, rep)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM artist WHERE verified=1`); n != 2 {
		t.Fatalf("verified=%d", n)
	}
	for _, id := range []string{"101", "202"} {
		if n := count(t, d, `SELECT COUNT(*) FROM external_link WHERE entity_type='artist' AND provider='apple' AND provider_id=?`, id); n != 1 {
			t.Fatalf("apple artist %s links=%d", id, n)
		}
	}
	var jp string
	if err := d.QueryRow(`SELECT join_phrase FROM recording_artist WHERE recording_id=? AND position=0`, rec).Scan(&jp); err != nil || jp != " & " {
		t.Fatalf("join phrase %q %v", jp, err)
	}
	if n := count(t, d, `SELECT COUNT(*) FROM release_artist WHERE release_id=?`, rel); n != 1 {
		t.Fatalf("release artists=%d", n)
	}
	// The same listen again lands on the same rows.
	rec2, rel2, rep2 := resolve(t, d, appleCreditsListen(t))
	if rec2 != rec || rel2 != rel || rep2.ArtistsCreated+rep2.RecordingsCreated+rep2.ReleasesCreated != 0 {
		t.Fatalf("second pass: %d %d %+v", rec2, rel2, rep2)
	}
}

func TestBrokenArtistCreditsFallBackToListenBrainzFields(t *testing.T) {
	for name, list := range map[string]any{
		"entry without name": []map[string]any{{"name": "A", "apple_id": "1"}, {"apple_id": "2"}},
		"not objects":        []string{"A", "B"},
		"empty":              []map[string]any{},
		"not a list":         "A",
	} {
		raw := lb(t, map[string]any{
			"artist_name": "A, B", "track_name": "Song",
			"additional_info": map[string]any{
				"artist_credits":     list,
				"artist_names":       []string{"A", "B"},
				"spotify_artist_ids": []string{"sa", "sb"},
			},
		})
		in := Parse(raw, Input{Artist: "A, B", Title: "Song"})
		if in.CreditsExplicit || len(in.Credits) != 2 || in.Credits[1].SpotifyID != "sb" || in.Credits[0].AppleID != "" {
			t.Fatalf("%s: %+v", name, in.Credits)
		}
	}
}

func TestExplicitCreditJoinPhraseKeptOverMapping(t *testing.T) {
	raw := lb(t, map[string]any{
		"artist_name": "A x B", "track_name": "Song",
		"additional_info": map[string]any{"artist_credits": []map[string]any{
			{"name": "A", "join_phrase": " x "}, {"name": "B"},
		}},
		"mbid_mapping": map[string]any{"artists": []map[string]any{
			{"artist_credit_name": "A", "artist_mbid": "m1", "join_phrase": " & "},
			{"artist_credit_name": "B", "artist_mbid": "m2", "join_phrase": ""},
		}},
	})
	in := Parse(raw, Input{Artist: "A x B", Title: "Song"})
	if in.Credits[0].JoinPhrase != " x " {
		t.Fatalf("join phrase %q", in.Credits[0].JoinPhrase)
	}
}

func TestExplicitCreditIDsAcceptURLs(t *testing.T) {
	raw := lb(t, map[string]any{
		"artist_name": "A", "track_name": "Song",
		"additional_info": map[string]any{"artist_credits": []map[string]any{{
			"name": "A", "apple_id": "https://music.apple.com/us/artist/a/303",
			"spotify_id": "https://open.spotify.com/artist/sss", "mbid": " m1 ",
		}}},
	})
	c := Parse(raw, Input{Artist: "A", Title: "Song"}).Credits[0]
	if c.AppleID != "303" || c.SpotifyID != "sss" || c.MBID != "m1" {
		t.Fatalf("credit: %+v", c)
	}
}
