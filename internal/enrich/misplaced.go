package enrich

import (
	"context"
	"database/sql"

	"younithm/internal/identity"
	"younithm/internal/providers"
)

// A listen that names an album but not its artists (Spotify and Apple
// histories) joins the only album of ours with that title. Another artist's
// song of the same name then lands on the wrong album: a cover of
// "Everything Goes On" on Porter Robinson's single. Matching undoes that with
// proof from the catalogue, never names:
//
//   - a track the recording is known to be (an id the listen named, or one
//     found by ISRC or lookup) lists none of the catalogue's albums our album
//     holds, and
//   - the tracklist of every such album that could be read credits none of the
//     track's artists, by the catalogue's artist ids (at least one was read),
//     and
//   - no catalogue answer the recording holds lists that album: one track's
//     word never outweighs another's that says it is there.
//
// A compilation or another edition credits the artist somewhere on its
// tracklist, so it stays. The recording then moves, with its plays from that
// album, to the catalogue's album, found or created by the resolver's rules
// (which never take an album crediting other artists by title). A recording
// edited by hand is left alone.

// misplacement is one album of ours a catalogue track proves the recording is
// not on.
type misplacement struct {
	release int64
	t       *providers.Track
}

// trackLinkMethods are the link methods that say which track a recording is;
// a fuzzy match may be wrong, so it proves nothing.
var trackLinkMethods = map[string]bool{
	"submitted_id": true, "submitted_mbid": true, "isrc": true, "lookup": true, "manual": true,
}

// misplaced finds the albums of ours that the held tracks prove the recording
// is not on. Tracklists come through the provider's cache.
func (m *Manager) misplaced(ctx context.Context, rec int64, held []heldTrack) ([]misplacement, error) {
	var out []misplacement
	seen := map[int64]bool{} // decided: proven off, or vouched for by an answer
	for _, h := range held {
		albums, err := m.albumIDs(ctx, rec, h.t.Provider)
		if err != nil {
			return nil, err
		}
		for rel, ids := range albums {
			if onRelease(*h.t, ids) {
				seen[rel] = true
			}
		}
	}
	for _, h := range held {
		if !trackLinkMethods[h.method] || len(h.t.Releases) == 0 || h.t.Releases[0].ProviderID == "" {
			continue
		}
		artists := map[string]bool{}
		for _, a := range h.t.Artists {
			if a.ProviderID != "" {
				artists[a.ProviderID] = true
			}
		}
		if len(artists) == 0 {
			continue
		}
		p, ok := m.matcher.Providers.Get(h.t.Provider)
		if !ok {
			continue
		}
		rl, ok := p.(providers.ReleaseTracksLookup)
		if !ok {
			continue
		}
		albums, err := m.albumIDs(ctx, rec, h.t.Provider)
		if err != nil {
			return nil, err
		}
		for rel, ids := range albums {
			if seen[rel] {
				continue
			}
			read, credited := false, false
			for _, id := range ids {
				tracks, err := rl.LookupReleaseTracks(ctx, id)
				if err != nil {
					if isRateLimited(err) {
						return nil, err
					}
					continue // unreadable proves nothing
				}
				read = true
				for _, x := range tracks {
					if x.ProviderID == h.t.ProviderID {
						credited = true
					}
					for _, a := range x.Artists {
						if artists[a.ProviderID] {
							credited = true
						}
					}
				}
			}
			if read && !credited {
				seen[rel] = true
				out = append(out, misplacement{release: rel, t: h.t})
			}
		}
	}
	return out, nil
}

// albumIDs are the albums the recording is on that hold album ids of the
// provider, with those ids.
func (m *Manager) albumIDs(ctx context.Context, rec int64, provider string) (map[int64][]string, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT rr.release_id, l.provider_id FROM recording_release rr
JOIN external_link l ON l.entity_type = 'release' AND l.entity_id = rr.release_id AND l.provider = ? AND l.status IN ('auto', 'confirmed')
WHERE rr.recording_id = ?`, provider, rec)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64][]string{}
	for rows.Next() {
		var rel int64
		var id string
		if err := rows.Scan(&rel, &id); err != nil {
			return nil, err
		}
		out[rel] = append(out[rel], id)
	}
	return out, rows.Err()
}

// moveOffRelease takes the recording off an album it was proven not to be on
// and puts it, with its plays from that album, on the catalogue's album.
func moveOffRelease(ctx context.Context, tx *sql.Tx, rec int64, mp misplacement) error {
	if edited, err := handEdited(ctx, tx, rec); err != nil || edited {
		return err
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM recording_release WHERE recording_id = ? AND release_id = ?`, rec, mp.release)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil // already gone
	}
	rr := mp.t.Releases[0]
	in := identity.Input{Album: rr.Title}
	switch mp.t.Provider {
	case providers.Spotify:
		in.SpotifyAlbumID = rr.ProviderID
	case providers.AppleMusic:
		in.AppleAlbumID = rr.ProviderID
	case providers.MusicBrainz:
		in.ReleaseMBID = rr.ProviderID
	}
	for _, a := range rr.Artists {
		in.AlbumArtists = append(in.AlbumArtists, identity.CreditFor(mp.t.Provider, a.ProviderID, a.Name))
	}
	target, err := identity.ReleaseFor(ctx, tx, in, rec)
	if err != nil {
		return err
	}
	var to any
	if target != 0 && target != mp.release {
		to = target
	}
	_, err = tx.ExecContext(ctx, `UPDATE scrobble SET release_id = ? WHERE recording_id = ? AND release_id = ?`, to, rec, mp.release)
	return err
}
