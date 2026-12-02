package edit

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"younithm/internal/artwork"
	"younithm/internal/names"
)

// PairSide is one entry of a pair flagged as maybe one: a track, or an album.
// Albums lists a track's albums; an album has Tracks and Date instead.
type PairSide struct {
	ID         int64        `json:"id"`
	Title      string       `json:"title"`
	Artists    string       `json:"artists"`
	Albums     []AlbumPlays `json:"albums"`
	DurationMs int64        `json:"duration_ms,omitempty"`
	Plays      int64        `json:"plays"`
	Image      string       `json:"image,omitempty"`
	Links      []HeldID     `json:"links"`
	Tracks     int64        `json:"tracks,omitempty"`
	Date       string       `json:"date,omitempty"`
}

// AlbumPlays is an album the track is on and how many of its plays came from it.
type AlbumPlays struct {
	Title string `json:"title"`
	Plays int64  `json:"plays"`
}

// HeldID is a catalogue id the track holds (auto or confirmed).
type HeldID struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
}

// Pair is a flagged pair of tracks or albums waiting for a person: the older first.
type Pair struct {
	ID     int64    `json:"id"`
	Kind   string   `json:"kind"`
	Reason string   `json:"reason"`
	A      PairSide `json:"a"`
	B      PairSide `json:"b"`
}

// pairsFrom are the flags whose two tracks, or two albums, both still exist.
const pairsFrom = `merge_candidate c
		LEFT JOIN recording ra ON c.kind = 'recording' AND ra.id = c.entity_id LEFT JOIN recording rb ON c.kind = 'recording' AND rb.id = c.other_id
		LEFT JOIN release la ON c.kind = 'release' AND la.id = c.entity_id LEFT JOIN release lb ON c.kind = 'release' AND lb.id = c.other_id
		WHERE ((ra.id IS NOT NULL AND rb.id IS NOT NULL) OR (la.id IS NOT NULL AND lb.id IS NOT NULL))`

// ReviewPairs lists flagged track and album pairs after candidate id after,
// oldest flag first, with what tells the two apart.
func ReviewPairs(ctx context.Context, db Querier, after int64, limit int) ([]Pair, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := db.QueryContext(ctx, `SELECT c.id, c.kind, c.reason, c.entity_id, c.other_id FROM `+pairsFrom+`
		AND c.id > ? ORDER BY c.id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	type flag struct {
		id           int64
		kind, reason string
		a, b         int64
	}
	var fs []flag
	for rows.Next() {
		var f flag
		if err := rows.Scan(&f.id, &f.kind, &f.reason, &f.a, &f.b); err != nil {
			rows.Close()
			return nil, err
		}
		fs = append(fs, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]Pair, 0, len(fs))
	for _, f := range fs {
		side := pairSide
		if f.kind == KindRelease {
			side = albumSide
		}
		a, err := side(ctx, db, f.a)
		if err != nil {
			return nil, err
		}
		b, err := side(ctx, db, f.b)
		if err != nil {
			return nil, err
		}
		out = append(out, Pair{ID: f.id, Kind: f.kind, Reason: f.reason, A: a, B: b})
	}
	return out, nil
}

// CountReviewPairs is how many flagged track and album pairs wait for a person.
func CountReviewPairs(ctx context.Context, db Querier) (int64, error) {
	var n int64
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+pairsFrom).Scan(&n)
	return n, err
}

// albumSide is an album of a flagged pair: its album artists, date, tracks,
// plays, cover and the catalogue ids it holds.
func albumSide(ctx context.Context, db Querier, id int64) (PairSide, error) {
	s := PairSide{ID: id, Albums: []AlbumPlays{}}
	var artists, img, date sql.NullString
	err := db.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(x.display_name, ''), x.title), `+names.LineSQL(names.Release, "x.id")+`, x.release_date,
		(SELECT COUNT(*) FROM recording_release rr WHERE rr.release_id = x.id),
		(SELECT COUNT(*) FROM scrobble s WHERE s.release_id = x.id), `+artwork.ReleaseImage("x")+`
		FROM release x WHERE x.id = ?`, id).Scan(&s.Title, &artists, &date, &s.Tracks, &s.Plays, &img)
	if err != nil {
		return s, err
	}
	s.Artists, s.Date = artists.String, date.String
	if img.String != "" {
		s.Image = artwork.URL(artwork.KindRelease, id, img.String)
	}
	s.Links, err = heldIDs(ctx, db, KindRelease, id)
	return s, err
}

func heldIDs(ctx context.Context, db Querier, kind string, id int64) ([]HeldID, error) {
	rows, err := db.QueryContext(ctx, `SELECT provider, provider_id FROM external_link
		WHERE entity_type = ? AND entity_id = ? AND status IN ('auto', 'confirmed') ORDER BY provider, provider_id`, kind, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []HeldID{}
	for rows.Next() {
		var l HeldID
		if err := rows.Scan(&l.Provider, &l.ID); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func pairSide(ctx context.Context, db Querier, id int64) (PairSide, error) {
	s := PairSide{ID: id}
	var artists, img sql.NullString
	var dur, imgID sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(x.display_name, ''), x.title), `+names.LineSQL(names.Recording, "x.id")+`, x.duration_ms,
		(SELECT COUNT(*) FROM scrobble s WHERE s.recording_id = x.id),
		(SELECT `+artwork.ReleaseImage("rel")+` FROM recording_release rr JOIN release rel ON rel.id = rr.release_id
			WHERE rr.recording_id = x.id AND COALESCE(`+artwork.ReleaseImage("rel")+`, '') <> '' ORDER BY rr.is_primary DESC, rel.id LIMIT 1),
		(SELECT rel.id FROM recording_release rr JOIN release rel ON rel.id = rr.release_id
			WHERE rr.recording_id = x.id AND COALESCE(`+artwork.ReleaseImage("rel")+`, '') <> '' ORDER BY rr.is_primary DESC, rel.id LIMIT 1)
		FROM recording x WHERE x.id = ?`, id).Scan(&s.Title, &artists, &dur, &s.Plays, &img, &imgID)
	if err != nil {
		return s, err
	}
	s.Artists, s.DurationMs = artists.String, dur.Int64
	if img.String != "" && imgID.Valid {
		s.Image = artwork.URL(artwork.KindRelease, imgID.Int64, img.String)
	}
	rows, err := db.QueryContext(ctx, `SELECT COALESCE(NULLIF(rel.display_name, ''), rel.title),
		(SELECT COUNT(*) FROM scrobble s WHERE s.recording_id = rr.recording_id AND s.release_id = rel.id) AS n
		FROM recording_release rr JOIN release rel ON rel.id = rr.release_id WHERE rr.recording_id = ?
		ORDER BY n DESC, rr.is_primary DESC, rel.id`, id)
	if err != nil {
		return s, err
	}
	s.Albums = []AlbumPlays{}
	for rows.Next() {
		var a AlbumPlays
		if err := rows.Scan(&a.Title, &a.Plays); err != nil {
			rows.Close()
			return s, err
		}
		s.Albums = append(s.Albums, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return s, err
	}
	s.Links, err = heldIDs(ctx, db, KindRecording, id)
	return s, err
}

// KeepApart records that a and b are two entries: their flag goes, and
// matching never flags or merges the pair again. One undoable edit.
func (e *Editor) KeepApart(ctx context.Context, actor, kind string, a, b int64) (*Result, error) {
	if _, ok := kindTable[kind]; !ok {
		return nil, invalid("bad_kind", "kind must be artist, recording or release")
	}
	if a == b {
		return nil, invalid("same_entity", "an entry is not apart from itself")
	}
	if a > b {
		a, b = b, a
	}
	return e.run(ctx, actor, func(tx *sql.Tx) (*draft, error) {
		ra, err := e.entityExists(ctx, tx, kind, a)
		if err != nil {
			return nil, err
		}
		if _, err := e.entityExists(ctx, tx, kind, b); err != nil {
			return nil, err
		}
		cs, err := pairFlags(ctx, tx, kind, a, b)
		if err != nil {
			return nil, err
		}
		if _, ok, err := readRow(ctx, tx, "merge_rejection", Row{"kind": kind, "entity_id": a, "other_id": b}, tables["merge_rejection"].cols); err != nil {
			return nil, err
		} else if !ok {
			cs = append(cs, Change{Table: "merge_rejection", Key: Row{"kind": kind, "entity_id": a, "other_id": b},
				After: Row{"kind": kind, "entity_id": a, "other_id": b, "created_at": e.now().UTC().Format("2006-01-02T15:04:05.000Z")}})
		}
		if len(cs) == 0 {
			return nil, invalid("no_change", "already kept apart")
		}
		name := str(ra[nameCol[kind]])
		return &draft{scope: "entity", entityType: kind, entityID: a,
			summary: fmt.Sprintf("Keep %s %d and %d apart (%s)", kind, a, b, strings.TrimSpace(name)), changes: cs}, nil
	})
}

// pairFlags are the changes deleting the merge flags between a and b.
func pairFlags(ctx context.Context, tx Querier, kind string, a, b int64) ([]Change, error) {
	rows, err := queryRows(ctx, tx, `SELECT `+cols("merge_candidate")+` FROM merge_candidate
		WHERE kind = ? AND ((entity_id = ?2 AND other_id = ?3) OR (entity_id = ?3 AND other_id = ?2))`, kind, a, b)
	if err != nil {
		return nil, err
	}
	var cs []Change
	for _, r := range rows {
		cs = append(cs, Change{Table: "merge_candidate", Key: Row{"id": r["id"]}, Before: r})
	}
	return cs, nil
}

// entityFlags are the changes deleting every merge flag naming id, for an
// entry that is going away.
func entityFlags(ctx context.Context, tx Querier, kind string, id int64) ([]Change, error) {
	rows, err := queryRows(ctx, tx, `SELECT `+cols("merge_candidate")+` FROM merge_candidate
		WHERE kind = ?1 AND (entity_id = ?2 OR other_id = ?2)`, kind, id)
	if err != nil {
		return nil, err
	}
	var cs []Change
	for _, r := range rows {
		cs = append(cs, Change{Table: "merge_candidate", Key: Row{"id": r["id"]}, Before: r})
	}
	return cs, nil
}
