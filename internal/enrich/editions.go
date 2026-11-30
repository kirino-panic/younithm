package enrich

import (
	"context"
	"database/sql"
	"errors"
	"log"

	"younithm/internal/identity"
	"younithm/internal/providers"
	"younithm/internal/providers/match"
)

// A catalogue can sell one album under several ids. A listen naming an id we
// have not seen, with no saved answer to say what it is, makes a new album,
// because two ids of one catalogue can also be two editions. Such an album holds only the id the listen named, so the track jobs, which have
// usually run already, never ask what it is. matchListenAlbums asks: it gets
// the album's barcode and, when that shows it is an album we already have,
// merges the new one into it.

type listenAlbum struct {
	id            int64
	title         string
	provider, ref string
}

// matchListenAlbums looks up every album that holds a catalogue id from a
// listen and no barcode.
func (m *Manager) matchListenAlbums(ctx context.Context) {
	rows, err := m.db.QueryContext(ctx, `SELECT r.id, r.title, l.provider, l.provider_id
		FROM release r JOIN external_link l ON l.entity_type='release' AND l.entity_id=r.id
		WHERE l.provider IN (?, ?) AND l.match_method='submitted_id' AND l.status='auto'
		  AND NOT EXISTS (SELECT 1 FROM external_link u WHERE u.entity_type='release' AND u.entity_id=r.id AND u.provider=?)
		ORDER BY r.id`, providers.Spotify, providers.AppleMusic, identity.UPCProv)
	if err != nil {
		log.Printf("enrich: albums from listens: %v", err)
		return
	}
	var albums []listenAlbum
	for rows.Next() {
		var a listenAlbum
		if err := rows.Scan(&a.id, &a.title, &a.provider, &a.ref); err == nil {
			albums = append(albums, a)
		}
	}
	rows.Close()
	for _, a := range albums {
		if err := m.matchListenAlbum(ctx, a); err != nil {
			if isRateLimited(err) || ctx.Err() != nil {
				return // the next idle pass carries on
			}
			if !errors.Is(err, providers.ErrNotFound) {
				log.Printf("enrich: album %d from a listen: %v", a.id, err)
			}
		}
	}
}

func (m *Manager) albumLookup(provider string) (providers.AlbumLookup, bool) {
	p, ok := m.matcher.Providers.Get(provider)
	if !ok {
		return nil, false
	}
	al, ok := p.(providers.AlbumLookup)
	return al, ok
}

func (m *Manager) matchListenAlbum(ctx context.Context, a listenAlbum) error {
	al, ok := m.albumLookup(a.provider)
	if !ok {
		return nil
	}
	got, err := m.getAlbum(ctx, al, a.provider, a.ref)
	if err != nil {
		return err
	}
	upc := providers.NormalizeBarcode(got.UPC)
	if upc == "" {
		return nil
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	owner, err := identity.FindByLink(ctx, tx, identity.KindRelease, identity.UPCProv, upc)
	tx.Rollback() // the write pool has one connection: free it before more calls
	if err != nil || owner == a.id {
		return err
	}
	if owner == 0 {
		return m.keepBarcode(ctx, a.id, upc, got.Date)
	}
	var title string
	if err := m.db.QueryRowContext(ctx, `SELECT title FROM release WHERE id=?`, owner).Scan(&title); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	if identity.Norm(title) != identity.Norm(a.title) || m.o.Merge == nil || m.mergeUndone(ctx, identity.KindRelease, a.id, owner) {
		return m.flagAlbums(ctx, owner, a.id)
	}
	var apart bool
	if err := m.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM merge_rejection WHERE kind='release'
		AND ((entity_id=?1 AND other_id=?2) OR (entity_id=?2 AND other_id=?1)))`, a.id, owner).Scan(&apart); err != nil || apart {
		return err
	}
	if err := m.o.Merge(ctx, identity.KindRelease, a.id, owner); err != nil {
		return err
	}
	_, _ = m.db.ExecContext(ctx, `DELETE FROM merge_candidate WHERE kind='release' AND (entity_id=?1 OR other_id=?1)`, a.id)
	log.Printf("enrich: merged release %d into %d (a second %s id for the same album)", a.id, owner, a.provider)
	return nil
}

// keepBarcode records the barcode of an album we have no other copy of.
func (m *Manager) keepBarcode(ctx context.Context, release int64, upc, date string) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ref := identity.Ref{Provider: identity.UPCProv, ID: upc, Method: match.MethodLookup}
	if _, _, err := identity.AttachIDs(ctx, tx, identity.KindRelease, release, []identity.Ref{ref}); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE release SET release_date=COALESCE(release_date, NULLIF(?, '')) WHERE id=?`, date, release); err != nil {
		return err
	}
	return tx.Commit()
}

func (m *Manager) flagAlbums(ctx context.Context, a, b int64) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := identity.Candidate(ctx, tx, identity.KindRelease, a, b, "same barcode as the catalogue's album"); err != nil {
		return err
	}
	return tx.Commit()
}
