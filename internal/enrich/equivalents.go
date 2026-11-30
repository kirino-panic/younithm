package enrich

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"sort"

	"younithm/internal/identity"
	"younithm/internal/names"
	"younithm/internal/providers"
)

// Apple equivalents that matching did not take (see getTrack): a retired song
// id an export holds, the song Apple says stands for it now, and no album the
// plays named to prove it is the version that was played. Catalogue data
// cannot tell a reissue from another version, so a person decides:
//
//   - Accept links the song as the id the listen named (confirmed, pinned), as
//     a proven answer would be: its credits, ISRC and album follow on the next
//     match. A track that already holds the song is flagged as the same track.
//   - Reject remembers the pair, and the answer never counts for that track,
//     even if an album later proves it.

// unprovenEquivalents lists each pending pair: the track, the retired id it
// holds and Apple's cached answer, while the track neither holds the answer's
// song nor rejected it.
const unprovenEquivalents = `
SELECT l.entity_id AS rec, l.provider_id AS old, s.raw_json AS raw, json_extract(s.raw_json, '$.ProviderID') AS song
FROM provider_snapshot s
JOIN external_link l ON l.entity_type = 'recording' AND l.provider = 'apple' AND l.provider_id = s.provider_id AND l.status <> 'candidate'
WHERE s.provider = 'apple.track.unproven' AND s.kind = 'recording' AND s.status = 'ok'
  AND NOT EXISTS (SELECT 1 FROM external_link x WHERE x.entity_type = 'recording' AND x.entity_id = l.entity_id
    AND x.provider = 'apple' AND x.provider_id = json_extract(s.raw_json, '$.ProviderID') AND x.status <> 'candidate')
  AND NOT EXISTS (SELECT 1 FROM link_rejection j WHERE j.entity_type = 'recording' AND j.entity_id = l.entity_id
    AND j.provider = 'apple' AND j.provider_id = json_extract(s.raw_json, '$.ProviderID'))`

// pendingEquivalents counts the pairs awaiting a person (one per track and song).
func (m *Manager) pendingEquivalents(ctx context.Context) (int64, error) {
	var n int64
	err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT DISTINCT rec, song FROM (`+unprovenEquivalents+`))`).Scan(&n)
	return n, err
}

// rejectedAnswer reports whether a person rejected the song for the track.
func (m *Manager) rejectedAnswer(ctx context.Context, rec int64, t *providers.Track) (bool, error) {
	var n int
	err := m.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM link_rejection
WHERE entity_type = 'recording' AND entity_id = ? AND provider = ? AND provider_id = ?`, rec, t.Provider, t.ProviderID).Scan(&n)
	return n > 0, err
}

type namedAlbum struct {
	Title string `json:"title"`
	Plays int    `json:"plays"`
}

type equivalentSong struct {
	ID         string   `json:"id"`
	Title      string   `json:"title"`
	Artists    []string `json:"artists,omitempty"`
	Album      string   `json:"album,omitempty"`
	Date       string   `json:"date,omitempty"`
	DurationMs int      `json:"duration_ms,omitempty"`
	ISRCs      []string `json:"isrcs,omitempty"`
}

type equivalentItem struct {
	RecordingID int64          `json:"recording_id"`
	Title       string         `json:"title"`
	Artist      string         `json:"artist"`
	DurationMs  *int64         `json:"duration_ms"`
	Plays       int            `json:"plays"`
	Image       string         `json:"image,omitempty"`
	Links       []ownLink      `json:"links"`       // catalogue ids the track holds
	Albums      []namedAlbum   `json:"albums"`      // what the plays named, most played first
	RetiredIDs  []string       `json:"retired_ids"` // the export's ids Apple no longer knows
	Song        equivalentSong `json:"song"`
	HeldBy      *heldBy        `json:"held_by,omitempty"` // a track that already holds the song
}

type heldBy struct {
	RecordingID int64  `json:"recording_id"`
	Title       string `json:"title"`
}

func (h *Review) equivalents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	rows, err := h.read.QueryContext(ctx, `SELECT rec, old, raw, song FROM (`+unprovenEquivalents+`) ORDER BY rec, song, old LIMIT 500`)
	if err != nil {
		internal(w, "equivalents", err)
		return
	}
	var items []equivalentItem
	type pair struct {
		rec  int64
		song string
	}
	at := map[pair]int{}
	for rows.Next() {
		var rec int64
		var old, raw, song string
		if err := rows.Scan(&rec, &old, &raw, &song); err != nil {
			rows.Close()
			internal(w, "equivalents", err)
			return
		}
		key := pair{rec, song}
		if i, ok := at[key]; ok {
			items[i].RetiredIDs = append(items[i].RetiredIDs, old)
			continue
		}
		var t providers.Track
		if json.Unmarshal([]byte(raw), &t) != nil {
			continue
		}
		s := equivalentSong{ID: t.ProviderID, Title: t.Title, DurationMs: t.DurationMs, ISRCs: t.ISRCs}
		for _, a := range t.Artists {
			s.Artists = append(s.Artists, a.Name)
		}
		if len(t.Releases) > 0 {
			s.Album, s.Date = t.Releases[0].Title, t.Releases[0].Date
		}
		at[key] = len(items)
		items = append(items, equivalentItem{RecordingID: rec, RetiredIDs: []string{old}, Song: s})
	}
	rows.Close()
	for i := range items {
		it := &items[i]
		if err := h.read.QueryRowContext(ctx, `SELECT rec.title, rec.duration_ms, COALESCE(`+names.LineSQL(names.Recording, "rec.id")+`, '')
FROM recording rec WHERE rec.id = ?`, it.RecordingID).Scan(&it.Title, &it.DurationMs, &it.Artist); err != nil {
			internal(w, "equivalents", err)
			return
		}
		own := reviewItem{RecordingID: it.RecordingID}
		if err := h.own(r, &own); err != nil {
			internal(w, "equivalents", err)
			return
		}
		it.Plays, it.Image, it.Links = own.Plays, own.Image, own.Links
		if it.Albums, err = h.namedAlbums(ctx, it.RecordingID); err != nil {
			internal(w, "equivalents", err)
			return
		}
		var hb heldBy
		err := h.read.QueryRowContext(ctx, `SELECT r.id, r.title FROM external_link l JOIN recording r ON r.id = l.entity_id
WHERE l.entity_type = 'recording' AND l.provider = 'apple' AND l.provider_id = ? AND l.status <> 'candidate' AND l.entity_id <> ?
ORDER BY l.id LIMIT 1`, it.Song.ID, it.RecordingID).Scan(&hb.RecordingID, &hb.Title)
		if err == nil {
			it.HeldBy = &hb
		} else if !errors.Is(err, sql.ErrNoRows) {
			internal(w, "equivalents", err)
			return
		}
	}
	if items == nil {
		items = []equivalentItem{}
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

// namedAlbums are the album names the track's plays carried, with play counts.
func (h *Review) namedAlbums(ctx context.Context, rec int64) ([]namedAlbum, error) {
	rows, err := h.read.QueryContext(ctx, `SELECT trim(raw_album), COUNT(*) FROM scrobble
WHERE recording_id = ? AND trim(COALESCE(raw_album, '')) <> '' GROUP BY 1`, rec)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []namedAlbum{}
	for rows.Next() {
		var a namedAlbum
		if err := rows.Scan(&a.Title, &a.Plays); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Plays > out[j].Plays })
	return out, rows.Err()
}

type equivalentChoice struct {
	RecordingID int64  `json:"recording_id"`
	SongID      string `json:"song_id"`
}

// choice reads the body and checks the pair is pending.
func (h *Review) choice(w http.ResponseWriter, r *http.Request) (equivalentChoice, bool) {
	var in equivalentChoice
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil || in.RecordingID <= 0 || in.SongID == "" {
		apiError(w, 400, `expected {"recording_id": n, "song_id": "..."}`)
		return in, false
	}
	var n int
	if err := h.m.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM (`+unprovenEquivalents+`) WHERE rec = ? AND song = ?`,
		in.RecordingID, in.SongID).Scan(&n); err != nil {
		internal(w, "equivalent", err)
		return in, false
	}
	if n == 0 {
		apiError(w, 404, "nothing pending for that track and song")
		return in, false
	}
	return in, true
}

func (h *Review) acceptEquivalent(w http.ResponseWriter, r *http.Request) {
	in, ok := h.choice(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	tx, err := h.m.db.BeginTx(ctx, nil)
	if err != nil {
		internal(w, "accept equivalent", err)
		return
	}
	defer tx.Rollback()
	owner, err := identity.FindByLink(ctx, tx, identity.KindRecording, providers.AppleMusic, in.SongID)
	if err != nil {
		internal(w, "accept equivalent", err)
		return
	}
	// As the id the listen named: its credits replace the artist string.
	if _, err := tx.ExecContext(ctx, `
INSERT INTO external_link (entity_type, entity_id, provider, provider_id, match_method, confidence, status, pinned)
VALUES ('recording', ?, 'apple', ?, 'submitted_id', 1, 'confirmed', 1)
ON CONFLICT(entity_type, entity_id, provider, provider_id) DO UPDATE SET status='confirmed', pinned=1`, in.RecordingID, in.SongID); err != nil {
		internal(w, "accept equivalent", err)
		return
	}
	if owner != 0 && owner != in.RecordingID {
		if err := identity.Candidate(ctx, tx, identity.KindRecording, in.RecordingID, owner, "same apple id"); err != nil {
			internal(w, "accept equivalent", err)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		internal(w, "accept equivalent", err)
		return
	}
	if err := h.m.Requeue(ctx, in.RecordingID); err != nil {
		internal(w, "accept equivalent", err)
		return
	}
	h.m.Wake()
	writeJSON(w, 200, map[string]any{"recording_id": in.RecordingID, "song_id": in.SongID, "status": "accepted"})
}

func (h *Review) rejectEquivalent(w http.ResponseWriter, r *http.Request) {
	in, ok := h.choice(w, r)
	if !ok {
		return
	}
	if _, err := h.m.db.ExecContext(r.Context(), `INSERT OR IGNORE INTO link_rejection (entity_type, entity_id, provider, provider_id)
VALUES ('recording', ?, 'apple', ?)`, in.RecordingID, in.SongID); err != nil {
		internal(w, "reject equivalent", err)
		return
	}
	writeJSON(w, 200, map[string]any{"recording_id": in.RecordingID, "song_id": in.SongID, "status": "rejected"})
}
