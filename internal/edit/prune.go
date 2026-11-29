package edit

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"strings"
	"time"
)

// Empty entities are deleted, never kept as shells:
//
//   - a track no scrobble plays;
//   - an album with no tracks and no scrobble played from it;
//   - an artist credited on no track or album and named by no split rule.
//
// Every edit removes what it empties (what was in use before it and is not
// after) as part of the same edit, so undoing it brings them back. Undo itself
// prunes nothing, to stay the exact inverse, and an edit leaves alone what was
// already empty before it.
// PruneEmpty sweeps the whole library for what other writers left behind: an
// undone import, re-matching, a re-scan.
const (
	emptyRecording = `NOT EXISTS (SELECT 1 FROM scrobble s WHERE s.recording_id = x.id)`
	emptyRelease   = `NOT EXISTS (SELECT 1 FROM recording_release rr WHERE rr.release_id = x.id)
	  AND NOT EXISTS (SELECT 1 FROM scrobble s WHERE s.release_id = x.id)`
	emptyArtist = `NOT EXISTS (SELECT 1 FROM recording_artist ra WHERE ra.artist_id = x.id)
	  AND NOT EXISTS (SELECT 1 FROM release_artist ra WHERE ra.artist_id = x.id)
	  AND NOT EXISTS (SELECT 1 FROM artist_split sp WHERE sp.artist_id = x.id)`
)

// pruneOrder is the order a round checks kinds in: a deleted track can empty
// its album and its artists, a deleted album its artists.
var pruneOrder = []struct{ kind, empty string }{
	{KindRecording, emptyRecording},
	{KindRelease, emptyRelease},
	{KindArtist, emptyArtist},
}

// entitySet holds entity ids by kind.
type entitySet map[string]map[int64]bool

func (s entitySet) add(kind string, v any) {
	var id int64
	switch n := v.(type) {
	case int64:
		id = n
	case int:
		id = int64(n)
	case float64:
		id = int64(n)
	default:
		return
	}
	if id == 0 {
		return
	}
	if s[kind] == nil {
		s[kind] = map[int64]bool{}
	}
	s[kind][id] = true
}

func (s entitySet) empty() bool {
	for _, m := range s {
		if len(m) > 0 {
			return false
		}
	}
	return true
}

// touched are the entities a list of changes may have left empty: those a
// scrobble, credit, track listing or split rule pointed at before or after.
func touched(cs []Change) entitySet {
	s := entitySet{}
	for _, c := range cs {
		for _, r := range []Row{c.Key, c.Before, c.After} {
			if r == nil {
				continue
			}
			switch c.Table {
			case "scrobble", "recording_release":
				s.add(KindRecording, r["recording_id"])
				s.add(KindRelease, r["release_id"])
			case "recording_artist":
				s.add(KindArtist, r["artist_id"])
			case "release_artist":
				s.add(KindArtist, r["artist_id"])
			case "artist_split":
				s.add(KindArtist, r["artist_id"])
			}
		}
	}
	return s
}

// prune deletes, in rounds, every candidate that is empty, then whatever those
// deletions emptied in turn. Each round's changes are applied before the next
// looks, and all are returned, applied, for the caller to log. A nil cand
// checks the whole library.
func prune(ctx context.Context, tx *sql.Tx, cand entitySet) ([]Change, error) {
	var all []Change
	whole := cand == nil
	for round := 0; whole || !cand.empty(); round++ {
		if round > 20 {
			return nil, fmt.Errorf("edit: pruning did not settle")
		}
		d := &deleter{ctx: ctx, tx: tx, done: map[string]bool{}}
		for _, k := range pruneOrder {
			ids, err := emptyIDs(ctx, tx, k.kind, k.empty, cand, whole)
			if err != nil {
				return nil, err
			}
			for _, id := range ids {
				switch k.kind {
				case KindRecording:
					err = d.recording(id)
				case KindRelease:
					err = d.releaseRow(id)
				case KindArtist:
					err = d.artist(id)
				}
				if err != nil {
					return nil, err
				}
			}
		}
		if len(d.cs) == 0 {
			break
		}
		for i, c := range d.cs {
			done, err := apply(ctx, tx, c)
			if err != nil {
				return nil, err
			}
			d.cs[i] = done
		}
		if err := dropFlags(ctx, tx, d.cs); err != nil {
			return nil, err
		}
		all = append(all, d.cs...)
		cand, whole = touched(d.cs), false
	}
	return all, nil
}

// inUseOf keeps the candidates that are not empty now.
func inUseOf(ctx context.Context, tx *sql.Tx, cand entitySet) (entitySet, error) {
	out := entitySet{}
	for _, k := range pruneOrder {
		if len(cand[k.kind]) == 0 {
			continue
		}
		empty, err := emptyIDs(ctx, tx, k.kind, k.empty, cand, false)
		if err != nil {
			return nil, err
		}
		gone := map[int64]bool{}
		for _, id := range empty {
			gone[id] = true
		}
		for id := range cand[k.kind] {
			if !gone[id] {
				out.add(k.kind, id)
			}
		}
	}
	return out, nil
}

// emptyIDs returns the candidates of one kind that are empty (every entity of
// the kind when whole).
func emptyIDs(ctx context.Context, tx *sql.Tx, kind, empty string, cand entitySet, whole bool) ([]int64, error) {
	q := `SELECT x.id FROM ` + kindTable[kind] + ` x WHERE ` + empty
	var args []any
	if !whole {
		if len(cand[kind]) == 0 {
			return nil, nil
		}
		q += ` AND x.id IN (SELECT value FROM json_each(?))`
		var b strings.Builder
		b.WriteByte('[')
		first := true
		for id := range cand[kind] {
			if !first {
				b.WriteByte(',')
			}
			first = false
			fmt.Fprintf(&b, "%d", id)
		}
		b.WriteByte(']')
		args = append(args, b.String())
	}
	rows, err := tx.QueryContext(ctx, q+` ORDER BY x.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// dropFlags removes merge flags that name a deleted entity: there is nothing
// left to merge. Flags are not part of the edit log.
func dropFlags(ctx context.Context, tx *sql.Tx, cs []Change) error {
	for _, c := range cs {
		if c.After != nil || c.Before == nil {
			continue
		}
		var kind string
		for k, t := range kindTable {
			if t == c.Table {
				kind = k
			}
		}
		if kind == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM merge_candidate WHERE kind = ? AND (entity_id = ?2 OR other_id = ?2)`,
			kind, c.Key["id"]); err != nil {
			return err
		}
	}
	return nil
}

// PruneEmpty deletes every empty track, album and artist in the library (see
// the rules above) as one logged, undoable edit. It returns nil when there was
// nothing to delete.
func (e *Editor) PruneEmpty(ctx context.Context, actor string) (*Result, error) {
	tx, err := e.DB.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	cs, err := prune(ctx, tx, nil)
	if err != nil || len(cs) == 0 {
		return nil, err
	}
	n := map[string]int{}
	for _, c := range cs {
		if c.After == nil && (c.Table == "artist" || c.Table == "recording" || c.Table == "release") {
			n[c.Table]++
		}
	}
	d := &draft{scope: "bulk", entityType: KindRecording, summary: fmt.Sprintf("Remove empty entries: %d tracks, %d albums, %d artists",
		n["recording"], n["release"], n["artist"]), changes: cs}
	id, err := e.log(ctx, tx, actor, d, 0)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Result{EditID: id, Summary: d.summary, Changes: len(cs)}, nil
}

// RunPruner runs PruneEmpty now and then every interval until ctx ends.
func (e *Editor) RunPruner(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if res, err := e.PruneEmpty(ctx, "cleanup"); err != nil {
			if ctx.Err() == nil {
				log.Printf("edit: removing empty entries: %v", err)
			}
		} else if res != nil {
			log.Printf("edit: %s (edit #%d)", res.Summary, res.EditID)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
