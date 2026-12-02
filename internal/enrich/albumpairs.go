package enrich

import (
	"context"
	"strings"

	"younithm/internal/identity"
)

// ReasonSameTitleAlbum flags two albums with one title that nothing tells apart.
const ReasonSameTitleAlbum = "same title"

// albumTitleKey is the title two albums share when they may be one: case and
// spacing aside, and without the " - Single" or " - EP" Apple adds.
func albumTitleKey(title string) string {
	k := identity.Norm(title)
	for _, suf := range []string{" - single", " - ep"} {
		k = strings.TrimSuffix(k, suf)
	}
	return k
}

// flagSameTitleAlbums flags album pairs with one title (see albumTitleKey)
// for a person, unless something tells them apart: album artists that share
// no one, or barcodes that share none. A missing album artist or barcode
// tells nothing, so it never keeps a pair from being flagged. Pairs already
// flagged, or kept apart, are left as they are.
func (m *Manager) flagSameTitleAlbums(ctx context.Context) (int, error) {
	rows, err := m.db.QueryContext(ctx, `SELECT id, title FROM release ORDER BY id`)
	if err != nil {
		return 0, err
	}
	groups := map[string][]int64{}
	for rows.Next() {
		var id int64
		var title string
		if err := rows.Scan(&id, &title); err != nil {
			rows.Close()
			return 0, err
		}
		if k := albumTitleKey(title); k != "" {
			groups[k] = append(groups[k], id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	added := 0
	for _, ids := range groups {
		for i, a := range ids {
			for _, b := range ids[i+1:] {
				res, err := m.db.ExecContext(ctx, `INSERT OR IGNORE INTO merge_candidate (kind, entity_id, other_id, reason)
SELECT 'release', ?1, ?2, ?3
WHERE (NOT EXISTS (SELECT 1 FROM release_artist WHERE release_id = ?1)
    OR NOT EXISTS (SELECT 1 FROM release_artist WHERE release_id = ?2)
    OR EXISTS (SELECT 1 FROM release_artist x JOIN release_artist y ON y.artist_id = x.artist_id
               WHERE x.release_id = ?1 AND y.release_id = ?2))
  AND NOT (EXISTS (SELECT 1 FROM external_link WHERE entity_type = 'release' AND entity_id = ?1 AND provider = ?4 AND status <> 'candidate')
       AND EXISTS (SELECT 1 FROM external_link WHERE entity_type = 'release' AND entity_id = ?2 AND provider = ?4 AND status <> 'candidate')
       AND NOT EXISTS (SELECT 1 FROM external_link x JOIN external_link y ON y.provider_id = x.provider_id
               WHERE x.entity_type = 'release' AND x.entity_id = ?1 AND x.provider = ?4 AND x.status <> 'candidate'
                 AND y.entity_type = 'release' AND y.entity_id = ?2 AND y.provider = ?4 AND y.status <> 'candidate'))`,
					a, b, ReasonSameTitleAlbum, identity.UPCProv)
				if err != nil {
					return added, err
				}
				if n, _ := res.RowsAffected(); n > 0 {
					added++
				}
			}
		}
	}
	return added, nil
}
