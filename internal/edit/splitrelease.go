package edit

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
)

// SplitOffRelease makes the track's version on album rel a track of its own:
// two recordings that share a title and an instrumental (a Vocaloid original
// and its sung release) but were joined by name. The new track takes:
//
//   - the album, and every play from it;
//   - the catalogue ids whose answer lists that album, and the ISRCs only
//     those answers carry, so later listens with those ids find it;
//   - the aliases only those plays were submitted under, so later listens
//     with that artist string find it too.
//
// Its artists are in, else the album's artists, else the track's. The
// original keeps everything else and, being edited by hand, is left alone by
// matching. One undoable edit.
func (e *Editor) SplitOffRelease(ctx context.Context, actor string, rec, rel int64, in []CreditIn) (*Result, error) {
	if len(in) > 50 {
		return nil, invalid("bad_value", "too many artists")
	}
	return e.run(ctx, actor, func(tx *sql.Tx) (*draft, error) {
		row, err := e.entityExists(ctx, tx, KindRecording, rec)
		if err != nil {
			return nil, err
		}
		relRow, err := e.entityExists(ctx, tx, KindRelease, rel)
		if err != nil {
			return nil, err
		}
		p := newPlanner(ctx, tx, e.now())
		link, ok, err := readRow(ctx, tx, "recording_release", Row{"recording_id": rec, "release_id": rel}, tables["recording_release"].cols)
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, invalid("not_on_release", "recording %d is not on release %d", rec, rel)
		}
		var others, playsElsewhere int
		if err := tx.QueryRowContext(ctx, `SELECT
			(SELECT COUNT(*) FROM recording_release WHERE recording_id=?1 AND release_id<>?2),
			(SELECT COUNT(*) FROM scrobble WHERE recording_id=?1 AND (release_id IS NULL OR release_id<>?2))`, rec, rel).
			Scan(&others, &playsElsewhere); err != nil {
			return nil, err
		}
		if others == 0 && playsElsewhere == 0 {
			return nil, invalid("nothing_left", "this is the track's only album; there is nothing to split it from")
		}

		// The new track and its credits.
		newID, err := p.nextID("recording")
		if err != nil {
			return nil, err
		}
		cs := []Change{{Table: "recording", Key: Row{"id": newID},
			After: Row{"id": newID, "title": row["title"], "duration_ms": row["duration_ms"]}}}
		var credits []Row
		if len(in) > 0 {
			ids, ac, err := p.credits(in)
			if err != nil {
				return nil, err
			}
			cs = append(cs, ac...)
			for i, id := range ids {
				var jp, cn any
				if i < len(in)-1 && in[i].JoinPhrase != "" {
					jp = in[i].JoinPhrase
				}
				if in[i].CreditedName != "" {
					cn = in[i].CreditedName
				}
				credits = append(credits, Row{"artist_id": id, "position": int64(i), "join_phrase": jp, "credited_name": cn})
			}
		} else {
			if credits, err = queryRows(ctx, tx, `SELECT artist_id, position, join_phrase, credited_name FROM release_artist WHERE release_id=? ORDER BY position`, rel); err != nil {
				return nil, err
			}
			if len(credits) == 0 {
				if credits, err = queryRows(ctx, tx, `SELECT artist_id, position, join_phrase, credited_name FROM recording_artist WHERE recording_id=? ORDER BY position`, rec); err != nil {
					return nil, err
				}
			}
		}
		if len(credits) == 0 {
			return nil, invalid("no_artists", "give the track an artist first")
		}
		for _, c := range credits {
			n := Row{"recording_id": newID, "artist_id": c["artist_id"], "role": "primary", "position": c["position"],
				"join_phrase": c["join_phrase"], "credited_name": c["credited_name"]}
			cs = append(cs, Change{Table: "recording_artist", Key: pickKey(tables["recording_artist"], n), After: n})
		}

		// The album moves; the original gets another primary if it loses its own.
		cs = append(cs,
			Change{Table: "recording_release", Key: Row{"recording_id": rec, "release_id": rel}, Before: link},
			Change{Table: "recording_release", Key: Row{"recording_id": newID, "release_id": rel},
				After: Row{"recording_id": newID, "release_id": rel, "disc": link["disc"], "position": link["position"], "is_primary": int64(1)}})
		if canon(link["is_primary"]) == canon(int64(1)) && others > 0 {
			next, err := queryRows(ctx, tx, `SELECT release_id FROM recording_release WHERE recording_id=? AND release_id<>? ORDER BY release_id LIMIT 1`, rec, rel)
			if err != nil {
				return nil, err
			}
			cs = append(cs, Change{Table: "recording_release", Key: Row{"recording_id": rec, "release_id": next[0]["release_id"]},
				Before: Row{"is_primary": int64(0)}, After: Row{"is_primary": int64(1)}})
		}

		// Its plays follow.
		plays, err := queryRows(ctx, tx, `SELECT id, raw_artist, raw_title, edited_at FROM scrobble WHERE recording_id=? AND release_id=?`, rec, rel)
		if err != nil {
			return nil, err
		}
		if len(plays) == 0 {
			// An empty new track would be deleted with the ids it took.
			return nil, invalid("no_plays", "no plays are on that album")
		}
		stamp := p.now.Format("2006-01-02T15:04:05.000Z")
		moved := map[string]bool{}
		for _, s := range plays {
			cs = append(cs, Change{Table: "scrobble", Key: Row{"id": s["id"]},
				Before: Row{"recording_id": rec, "edited_at": s["edited_at"]}, After: Row{"recording_id": newID, "edited_at": stamp}})
			moved[RecordingKey(str(s["raw_artist"]), str(s["raw_title"]))] = true
		}

		lc, err := splitLinks(ctx, tx, rec, rel, newID)
		if err != nil {
			return nil, err
		}
		cs = append(cs, lc...)

		// Aliases only the moved plays were submitted under.
		kept, err := queryRows(ctx, tx, `SELECT DISTINCT raw_artist, raw_title FROM scrobble WHERE recording_id=? AND (release_id IS NULL OR release_id<>?)`, rec, rel)
		if err != nil {
			return nil, err
		}
		stays := map[string]bool{}
		for _, s := range kept {
			stays[RecordingKey(str(s["raw_artist"]), str(s["raw_title"]))] = true
		}
		aliases, err := queryRows(ctx, tx, `SELECT id, raw_string FROM alias WHERE kind=? AND entity_id=?`, KindRecording, rec)
		if err != nil {
			return nil, err
		}
		for _, a := range aliases {
			k := str(a["raw_string"])
			if moved[k] && !stays[k] {
				cs = append(cs, Change{Table: "alias", Key: Row{"id": a["id"]}, Before: Row{"entity_id": rec}, After: Row{"entity_id": newID}})
			}
		}

		return &draft{scope: "album", entityType: KindRecording, entityID: rec,
			summary: fmt.Sprintf("Split %s on %s into its own track", str(row["title"]), str(relRow["title"])), changes: cs}, nil
	})
}

// splitLinks moves to the new track the recording's catalogue links whose
// cached answer lists one of the album's ids from that catalogue, and the ISRC
// links only those answers carry.
func splitLinks(ctx context.Context, tx Querier, rec, rel, newID int64) ([]Change, error) {
	links, err := queryRows(ctx, tx, `SELECT l.id, l.provider, l.provider_id,
		EXISTS (SELECT 1 FROM provider_snapshot s, json_each(s.raw_json, '$.Releases') r
			JOIN external_link al ON al.entity_type='release' AND al.entity_id=?2 AND al.provider=l.provider
			  AND al.provider_id=json_extract(r.value, '$.ProviderID')
			WHERE s.provider IN (l.provider, l.provider || '.track') AND s.provider_id=l.provider_id AND s.kind='recording') AS on_album,
		(SELECT json_group_array(DISTINCT i.value) FROM provider_snapshot s, json_each(s.raw_json, '$.ISRCs') i
			WHERE s.provider IN (l.provider, l.provider || '.track') AND s.provider_id=l.provider_id AND s.kind='recording') AS isrcs
		FROM external_link l WHERE l.entity_type='recording' AND l.entity_id=?1`, rec, rel)
	if err != nil {
		return nil, err
	}
	goes, stays := map[string]bool{}, map[string]bool{}
	var cs []Change
	for _, l := range links {
		if l["provider"] == "isrc" {
			continue
		}
		isrcs := strings.Trim(str(l["isrcs"]), "[]")
		set := stays
		if canon(l["on_album"]) == canon(int64(1)) {
			set = goes
			cs = append(cs, Change{Table: "external_link", Key: Row{"id": l["id"]}, Before: Row{"entity_id": rec}, After: Row{"entity_id": newID}})
		}
		for _, i := range strings.Split(isrcs, ",") {
			if i = strings.Trim(i, `"`); i != "" {
				set[i] = true
			}
		}
	}
	for _, l := range links {
		if id := str(l["provider_id"]); l["provider"] == "isrc" && goes[id] && !stays[id] {
			cs = append(cs, Change{Table: "external_link", Key: Row{"id": l["id"]}, Before: Row{"entity_id": rec}, After: Row{"entity_id": newID}})
		}
	}
	return cs, nil
}
