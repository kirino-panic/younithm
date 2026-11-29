package enrich

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"younithm/internal/identity"
	"younithm/internal/providers"
	"younithm/internal/providers/snapshot"
)

// A retired id whose equivalent no album proves: Apple names a song on an
// album the plays did not name.
func refusedEquivalent(t *testing.T) (*idEnv, standInFake, int64, func(method, path, body string) (int, string)) {
	t.Helper()
	const dead = "1440879325"
	deluxe := providers.Track{Provider: providers.AppleMusic, ProviderID: "1440869921", Title: "Buddy Holly", DurationMs: 159600,
		ISRCs:    []string{"USIR29400034"},
		Artists:  []providers.Artist{{ProviderID: "115234", Name: "Weezer"}},
		Releases: []providers.ReleaseRef{{ProviderID: "1440869618", Title: "Weezer (Deluxe Edition)", Date: "1994-05-10"}}}
	ap := standInFake{&tidFake{catalogFake: &catalogFake{name: providers.AppleMusic, byID: map[string]providers.Track{deluxe.ProviderID: deluxe}},
		tids: map[string]providers.Track{dead: deluxe}}}
	e := newIDEnv(t, ap, offFake{providers.Spotify}, offFake{providers.MusicBrainz})
	in := identity.Input{Artist: "Weezer", Title: "Buddy Holly", Album: "Weezer", AppleSongID: dead, Credits: []identity.Credit{{Name: "Weezer"}}}
	rec, rel := e.listen(t, in)
	e.played(t, rec, rel, "Weezer")
	e.played(t, rec, rel, "Weezer")
	e.run(t)
	r := chi.NewRouter()
	NewReview(e.db, e.m, snapshot.New(e.db)).MountAt(r, "/admin", func(h http.Handler) http.Handler { return h })
	do := func(method, path, body string) (int, string) {
		req := httptest.NewRequest(method, "/admin"+path, strings.NewReader(body))
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Code, w.Body.String()
	}
	return e, ap, rec, do
}

func TestRefusedEquivalentsAreListedForReview(t *testing.T) {
	e, _, rec, do := refusedEquivalent(t)
	c, b := do("GET", "/review/equivalents", "")
	if c != 200 {
		t.Fatalf("list: %d %s", c, b)
	}
	var out struct{ Items []equivalentItem }
	if err := json.Unmarshal([]byte(b), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Items) != 1 {
		t.Fatalf("items = %s", b)
	}
	it := out.Items[0]
	if it.RecordingID != rec || it.Song.ID != "1440869921" || it.Song.Album != "Weezer (Deluxe Edition)" ||
		it.Artist != "Weezer" || len(it.RetiredIDs) != 1 || len(it.Albums) != 1 || it.Albums[0].Title != "Weezer" || it.Albums[0].Plays != 2 {
		t.Fatalf("item = %+v", it)
	}
	counts, err := e.m.Counts(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if counts["equivalents_pending"] != 1 || counts["review_pending"] != 1 {
		t.Fatalf("counts = %v", counts)
	}
}

// Accepting links the song as the id the listen named: on the next match its
// ISRC and credits follow, and the pair leaves the list.
func TestAcceptingAnEquivalentLinksTheSong(t *testing.T) {
	e, _, rec, do := refusedEquivalent(t)
	if c, b := do("POST", "/review/equivalents/accept", `{"recording_id":`+itoa(rec)+`,"song_id":"1440869921"}`); c != 200 {
		t.Fatalf("accept: %d %s", c, b)
	}
	e.run(t)
	if e.n(t, `SELECT COUNT(*) FROM external_link WHERE entity_type='recording' AND entity_id=? AND provider='apple' AND provider_id='1440869921' AND status='confirmed'`, rec) != 1 {
		t.Fatal("the song was not linked")
	}
	if e.n(t, `SELECT COUNT(*) FROM external_link WHERE entity_type='recording' AND entity_id=? AND provider='isrc' AND provider_id='USIR29400034'`, rec) != 1 {
		t.Fatal("the song's ISRC did not follow")
	}
	if e.n(t, `SELECT COUNT(*) FROM external_link WHERE entity_type='recording' AND entity_id=? AND provider='apple' AND provider_id='1440879325'`, rec) != 1 {
		t.Fatal("the retired id the export holds was dropped")
	}
	if _, b := do("GET", "/review/equivalents", ""); !strings.Contains(b, `"items":[]`) {
		t.Fatalf("still listed: %s", b)
	}
}

// Rejecting leaves the id unresolved for good, even once an album proves the
// answer.
func TestARejectedEquivalentNeverCounts(t *testing.T) {
	e, _, rec, do := refusedEquivalent(t)
	if c, b := do("POST", "/review/equivalents/reject", `{"recording_id":`+itoa(rec)+`,"song_id":"1440869921"}`); c != 200 {
		t.Fatalf("reject: %d %s", c, b)
	}
	if _, b := do("GET", "/review/equivalents", ""); !strings.Contains(b, `"items":[]`) {
		t.Fatalf("still listed: %s", b)
	}
	var rel int64
	if err := e.db.QueryRow(`SELECT release_id FROM recording_release WHERE recording_id=?`, rec).Scan(&rel); err != nil {
		t.Fatal(err)
	}
	e.albumHolds(t, rel, providers.AppleMusic, "1440869618")
	if err := e.m.Requeue(context.Background(), rec); err != nil {
		t.Fatal(err)
	}
	e.run(t)
	if e.n(t, `SELECT COUNT(*) FROM external_link WHERE entity_type='recording' AND entity_id=? AND provider='isrc'`, rec) != 0 {
		t.Fatal("a rejected answer was taken once an album proved it")
	}
	if c, _ := do("POST", "/review/equivalents/accept", `{"recording_id":`+itoa(rec)+`,"song_id":"1440869921"}`); c != 404 {
		t.Fatalf("accept after reject: %d, want 404", c)
	}
}
