package edit

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"younithm/internal/artwork"
	"younithm/internal/names"
)

// PairSide is one track of a pair flagged as maybe one song.
type PairSide struct {
	ID         int64        `json:"id"`
	Title      string       `json:"title"`
	Artists    string       `json:"artists"`
	Albums     []AlbumPlays `json:"albums"`
	DurationMs int64        `json:"duration_ms,omitempty"`
	Plays      int64        `json:"plays"`
	Image      string       `json:"image,omitempty"`
	Links      []HeldID     `json:"links"`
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

// Pair is a flagged pair of tracks waiting for a person: the older first.
type Pair struct {
	ID     int64    `json:"id"`
	Reason string   `json:"reason"`
	A      PairSide `json:"a"`
	B      PairSide `json:"b"`
}

// ReviewPairs lists flagged track pairs after candidate id after, oldest
// flag first, with what tells the two apart.
func ReviewPairs(ctx context.Context, db Querier, after int64, limit int) ([]Pair, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := db.QueryContext(ctx, `SELECT c.id, c.reason, c.entity_id, c.other_id FROM merge_candidate c
		JOIN recording a ON a.id = c.entity_id JOIN recording b ON b.id = c.other_id
		WHERE c.kind = 'recording' AND c.id > ? ORDER BY c.id LIMIT ?`, after, limit)
	if err != nil {
		return nil, err
	}
	type flag struct {
		id     int64
		reason string
		a, b   int64
	}
	var fs []flag
	for rows.Next() {
		var f flag
		if err := rows.Scan(&f.id, &f.reason, &f.a, &f.b); err != nil {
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
		a, err := pairSide(ctx, db, f.a)
		if err != nil {
			return nil, err
		}
		b, err := pairSide(ctx, db, f.b)
		if err != nil {
			return nil, err
		}
		out = append(out, Pair{ID: f.id, Reason: f.reason, A: a, B: b})
	}
	return out, nil
}

// CountReviewPairs is how many flagged track pairs wait for a person.
func CountReviewPairs(ctx context.Context, db Querier) (int64, error) {
	var n int64
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM merge_candidate c
		JOIN recording a ON a.id = c.entity_id JOIN recording b ON b.id = c.other_id WHERE c.kind = 'recording'`).Scan(&n)
	return n, err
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
	rows, err = db.QueryContext(ctx, `SELECT provider, provider_id FROM external_link
		WHERE entity_type = 'recording' AND entity_id = ? AND status IN ('auto', 'confirmed') ORDER BY provider, provider_id`, id)
	if err != nil {
		return s, err
	}
	defer rows.Close()
	s.Links = []HeldID{}
	for rows.Next() {
		var l HeldID
		if err := rows.Scan(&l.Provider, &l.ID); err != nil {
			return s, err
		}
		s.Links = append(s.Links, l)
	}
	return s, rows.Err()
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
