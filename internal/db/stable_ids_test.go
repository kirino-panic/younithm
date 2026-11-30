package db

import (
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
)

func TestStableIDsMigration(t *testing.T) {
	p, err := OpenPools(filepath.Join(t.TempDir(), "cfg"))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	d := p.Write
	goose.SetBaseFS(migrations)
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpTo(d, "migrations", 360); err != nil {
		t.Fatal(err)
	}
	run := func(q string) {
		t.Helper()
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	n := func(q string) int {
		t.Helper()
		var n int
		if err := d.QueryRow(q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	run(`INSERT INTO artist (id, name) VALUES (1, 'USAO')`)
	run(`INSERT INTO recording (id, title) VALUES (1, 'Knight Rider')`)
	run(`INSERT INTO release (id, title, created_at) VALUES (5, 'Knight Rider', '2026-11-29T21:00:00.000Z')`)
	run(`INSERT INTO recording_artist (recording_id, artist_id) VALUES (1, 1)`)
	run(`INSERT INTO recording_release (recording_id, release_id) VALUES (1, 5)`)
	run(`INSERT INTO scrobble (played_at, raw_artist, raw_title, recording_id, release_id) VALUES ('2026-11-29T21:00:00Z', 'USAO', 'Knight Rider', 1, 5)`)
	// A name release 5 took over, one of its own, and one of a deleted album.
	run(`INSERT INTO entity_name (entity_type, entity_id, lang, provider, provider_id, name, created_at) VALUES
	  ('release', 5, 'en', 'apple', 'x', 'L''été', '2026-11-27T07:00:00.000Z'),
	  ('release', 5, 'en', 'spotify', 'y', 'Knight Rider', '2026-11-29T21:05:00.000Z'),
	  ('release', 9, 'en', 'spotify', 'z', 'LANDSPACE', '2026-11-27T07:00:00.000Z')`)
	run(`INSERT INTO artwork_try (entity_type, entity_id, outcome, tried_at) VALUES ('release', 5, 'found', '2026-11-27T07:00:00.000Z')`)
	run(`INSERT INTO link_rejection (entity_type, entity_id, provider, provider_id) VALUES ('recording', 12, 'spotify', 'no')`)
	run(`INSERT INTO edit_log (actor, entity_type, entity_id, scope, before_json) VALUES
	  ('cleanup', 'recording', 1, 'bulk', '[{"t":"release","k":{"id":20},"r":null}]')`)

	if err := goose.UpTo(d, "migrations", 370); err != nil {
		t.Fatal(err)
	}

	if n(`SELECT COUNT(*) FROM entity_name`) != 1 || n(`SELECT COUNT(*) FROM entity_name WHERE name='Knight Rider'`) != 1 {
		t.Fatal("leftover names were kept, or the album's own was lost")
	}
	if n(`SELECT COUNT(*) FROM artwork_try`)+n(`SELECT COUNT(*) FROM link_rejection`) != 0 {
		t.Fatal("leftover rows were kept")
	}
	if n(`SELECT COUNT(*) FROM scrobble WHERE recording_id=1 AND release_id=5`) != 1 ||
		n(`SELECT COUNT(*) FROM recording_release`) != 1 || n(`SELECT COUNT(*) FROM recording_artist`) != 1 {
		t.Fatal("rebuilding the tables lost references")
	}
	if n(`SELECT COUNT(*) FROM sqlite_master WHERE name IN ('release_title_norm', 'release_group_mbid', 'artist_name_norm', 'recording_title_norm')`) != 4 {
		t.Fatal("an index was lost")
	}
	if n(`PRAGMA foreign_keys`) != 1 {
		t.Fatal("foreign keys were left off")
	}
	// Above the highest id ever seen, and never reused after a delete.
	run(`INSERT INTO release (title) VALUES ('a')`)
	if got := n(`SELECT MAX(id) FROM release`); got != 21 {
		t.Fatalf("next release id %d, want 21", got)
	}
	run(`INSERT INTO entity_name (entity_type, entity_id, lang, provider, provider_id, name) VALUES ('release', 21, 'en', 'spotify', 'a', 'a')`)
	run(`DELETE FROM release WHERE id=21`)
	if n(`SELECT COUNT(*) FROM entity_name WHERE entity_id=21`) != 0 {
		t.Fatal("deleting an album kept its names")
	}
	run(`INSERT INTO release (title) VALUES ('b')`)
	if got := n(`SELECT MAX(id) FROM release`); got != 22 {
		t.Fatalf("a deleted id was reused: %d", got)
	}
}
