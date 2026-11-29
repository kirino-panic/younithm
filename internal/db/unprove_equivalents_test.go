package db

import (
	"path/filepath"
	"testing"

	"github.com/pressly/goose/v3"
)

// Equivalents answers cached before the album rule: one whose album a play
// named stays, one whose album no play named is moved out of "apple.track"
// with the song id, ISRC and merge flag it made, and its track is queued again. Links
// that were there before the answer stay.
func TestUnproveAppleEquivalentsMigration(t *testing.T) {
	d, err := Open(filepath.Join(t.TempDir(), "cfg"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	goose.SetBaseFS(migrations)
	if err := goose.SetDialect("sqlite3"); err != nil {
		t.Fatal(err)
	}
	if err := goose.UpTo(d, "migrations", 350); err != nil {
		t.Fatal(err)
	}
	const at, before, after = "2026-11-29T12:00:00.000Z", "2026-11-27T00:00:00.000Z", "2026-11-29T12:00:00.100Z"
	for _, q := range []string{
		`INSERT INTO recording (id, title) VALUES (1, 'ADAMAS'), (2, 'Pop It'), (3, 'ADAMAS - LEO-NiNE ver.')`,
		`INSERT INTO release (id, title) VALUES (10, 'ADAMAS - EP'), (20, 'Pop It')`,
		`INSERT INTO recording_release (recording_id, release_id) VALUES (1, 10), (2, 20)`,
		`INSERT INTO scrobble (played_at, recording_id, release_id, raw_artist, raw_title, raw_album) VALUES
		  ('2020-01-01T00:00:00Z', 1, 10, 'LiSA', 'ADAMAS', 'ADAMAS - EP'), ('2020-01-01T00:00:00Z', 2, 20, 'A', 'Pop It', 'Pop It')`,
		`INSERT INTO external_link (entity_type, entity_id, provider, provider_id, match_method, status, created_at) VALUES
		  ('release', 10, 'apple', 'ep', 'lookup', 'auto', '` + before + `'),
		  ('release', 20, 'apple', 'popit-ep', 'lookup', 'auto', '` + before + `'),
		  ('recording', 1, 'apple', 'dead1', 'submitted_id', 'auto', '` + before + `'),
		  ('recording', 1, 'isrc', 'JPOLD0000001', 'lookup', 'auto', '` + before + `'),
		  ('recording', 1, 'apple', 'leo', 'submitted_id', 'auto', '` + after + `'),
		  ('recording', 1, 'isrc', 'JPU902002147', 'lookup', 'auto', '` + after + `'),
		  ('recording', 3, 'apple', 'leo', 'submitted_id', 'auto', '` + before + `'),
		  ('recording', 2, 'apple', 'dead2', 'submitted_id', 'auto', '` + before + `'),
		  ('recording', 2, 'apple', 'popit', 'submitted_id', 'auto', '` + after + `')`,
		`INSERT INTO provider_snapshot (provider, provider_id, kind, fetched_at, raw_json, status) VALUES
		  ('apple.track', 'dead1', 'recording', '` + at + `', '{"ProviderID":"leo","ISRCs":["JPU902002147"],"Releases":[{"ProviderID":"leo-nine"}]}', 'ok'),
		  ('apple.track', 'dead2', 'recording', '` + at + `', '{"ProviderID":"popit","ISRCs":["USA2P1451384"],"Releases":[{"ProviderID":"popit-ep"}]}', 'ok')`,
		`INSERT INTO enrichment_job (recording_id, status) VALUES (1, 'done'), (2, 'done')`,
		`INSERT INTO merge_candidate (kind, entity_id, other_id, reason) VALUES ('recording', 1, 3, 'same apple id')`,
	} {
		if _, err := d.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	if err := goose.UpTo(d, "migrations", 360); err != nil {
		t.Fatal(err)
	}
	n := func(q string, args ...any) int {
		t.Helper()
		var n int
		if err := d.QueryRow(q, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	link := func(rec int, prov, id string) int {
		return n(`SELECT COUNT(*) FROM external_link WHERE entity_type='recording' AND entity_id=? AND provider=? AND provider_id=?`, rec, prov, id)
	}
	if link(1, "apple", "leo") != 0 || link(1, "isrc", "JPU902002147") != 0 {
		t.Fatal("the unproven answer's song id or ISRC is still linked")
	}
	if n(`SELECT COUNT(*) FROM merge_candidate`) != 0 {
		t.Fatal("the flag against the answer's own recording was kept")
	}
	if link(1, "apple", "dead1") != 1 || link(1, "isrc", "JPOLD0000001") != 1 {
		t.Fatal("a link from before the answer was removed")
	}
	if n(`SELECT COUNT(*) FROM provider_snapshot WHERE provider='apple.track.unproven' AND provider_id='dead1'`) != 1 ||
		n(`SELECT COUNT(*) FROM provider_snapshot WHERE provider='apple.track' AND provider_id='dead1'`) != 0 {
		t.Fatal("the unproven answer was not cached apart")
	}
	if n(`SELECT COUNT(*) FROM enrichment_job WHERE recording_id=1 AND status='queued'`) != 1 {
		t.Fatal("the unproven answer's track was not queued again")
	}
	if link(2, "apple", "popit") != 1 || n(`SELECT COUNT(*) FROM provider_snapshot WHERE provider='apple.track' AND provider_id='dead2'`) != 1 ||
		n(`SELECT COUNT(*) FROM enrichment_job WHERE recording_id=2 AND status='done'`) != 1 {
		t.Fatal("an answer on an album the plays named was touched")
	}
}
