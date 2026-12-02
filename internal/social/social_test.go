package social

import (
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"younithm/internal/db"
	"younithm/internal/ingest"
	"younithm/internal/social/card"
)

// fakePDS is just enough of a PDS: sessions, the profile record, blobs
// and posts.
type fakePDS struct {
	mu      sync.Mutex
	profile map[string]any
	cid     int
	blobs   int
	posts   []map[string]any
	swaps   []string
}

func (f *fakePDS) server(t *testing.T) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		nsid := strings.TrimPrefix(r.URL.Path, "/xrpc/")
		send := func(v any) { w.Header().Set("Content-Type", "application/json"); json.NewEncoder(w).Encode(v) }
		if nsid != "com.atproto.server.createSession" && r.Header.Get("Authorization") != "Bearer acc" {
			w.WriteHeader(401)
			send(map[string]string{"error": "InvalidToken"})
			return
		}
		switch nsid {
		case "com.atproto.server.createSession":
			var in map[string]string
			json.NewDecoder(r.Body).Decode(&in)
			if in["password"] != "app-pw" {
				w.WriteHeader(401)
				send(map[string]string{"error": "AuthenticationRequired", "message": "Invalid identifier or password"})
				return
			}
			send(map[string]any{"did": "did:plc:me", "handle": "me.test", "accessJwt": "acc", "refreshJwt": "ref",
				"didDoc": map[string]any{"service": []map[string]string{{"id": "#atproto_pds", "type": "AtprotoPersonalDataServer", "serviceEndpoint": srv.URL}}}})
		case "com.atproto.repo.getRecord":
			if f.profile == nil {
				w.WriteHeader(400)
				send(map[string]string{"error": "RecordNotFound"})
				return
			}
			send(map[string]any{"cid": "cid" + string(rune('0'+f.cid)), "value": f.profile})
		case "com.atproto.repo.putRecord":
			var in struct {
				Record     map[string]any `json:"record"`
				SwapRecord string         `json:"swapRecord"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			f.swaps = append(f.swaps, in.SwapRecord)
			f.profile, f.cid = in.Record, f.cid+1
			send(map[string]string{"uri": "at://did:plc:me/app.bsky.actor.profile/self"})
		case "com.atproto.repo.uploadBlob":
			b, _ := io.ReadAll(r.Body)
			if len(b) == 0 || r.Header.Get("Content-Type") != "image/jpeg" {
				t.Errorf("blob: %d bytes, %s", len(b), r.Header.Get("Content-Type"))
			}
			f.blobs++
			send(map[string]any{"blob": map[string]any{"$type": "blob", "ref": map[string]string{"$link": "bafy"}, "mimeType": "image/jpeg", "size": len(b)}})
		case "com.atproto.repo.createRecord":
			var in struct {
				Record map[string]any `json:"record"`
			}
			json.NewDecoder(r.Body).Decode(&in)
			f.posts = append(f.posts, in.Record)
			send(map[string]string{"uri": "at://did:plc:me/app.bsky.feed.post/3abc"})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func track(a, t string) *Song { return &Song{Artist: a, Artists: a, Title: t} }

func TestBlueskyBadPassword(t *testing.T) {
	f := &fakePDS{}
	b := &Bluesky{Entry: f.server(t).URL, Identifier: "me.test", Password: "nope"}
	if err := b.Login(context.Background()); err != ErrAuth {
		t.Fatalf("err = %v", err)
	}
}

// fakeMastodon keeps an account's fields.
type fakeMastodon struct {
	note   string
	fields []Field
	writes int
	max    int
}

func (f *fakeMastodon) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/accounts/verify_credentials":
			json.NewEncoder(w).Encode(map[string]any{"acct": "me", "url": "https://x/@me", "source": map[string]any{"note": f.note, "fields": f.fields}})
		case "/api/v2/instance":
			json.NewEncoder(w).Encode(map[string]any{"configuration": map[string]any{"accounts": map[string]any{"max_profile_fields": f.max}}})
		case "/api/v1/accounts/update_credentials":
			if r.Method != http.MethodPatch {
				t.Errorf("method %s", r.Method)
			}
			r.ParseForm()
			if n, ok := r.PostForm["note"]; ok {
				f.note = n[0]
				f.writes++
				w.Write([]byte("{}"))
				return
			}
			var out []Field
			for i := 0; ; i++ {
				k := "fields_attributes[" + string(rune('0'+i)) + "]"
				if _, ok := r.PostForm[k+"[name]"]; !ok {
					break
				}
				if n := r.PostForm.Get(k + "[name]"); n != "" {
					out = append(out, Field{n, r.PostForm.Get(k + "[value]")})
				}
			}
			f.fields = out
			f.writes++
			w.Write([]byte("{}"))
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestPeriods(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/London")
	now := time.Date(2026, 12, 1, 8, 30, 0, 0, loc) // a Tuesday
	cases := []struct {
		p, start, due, next, label string
	}{
		{"week", "2026-11-23", "2026-11-30 09:00", "2026-12-07 09:00", "Nov 23 – 29, 2026"},
		{"month", "2026-11-01", "2026-12-01 09:00", "2026-12-01 09:00", "November 2026"},
		{"year", "2025-01-01", "2026-01-01 09:00", "2027-01-01 09:00", "2025"},
	}
	for _, c := range cases {
		start, due := lastPeriod(c.p, now, loc, 9)
		if start.Format("2006-01-02") != c.start || due.Format("2006-01-02 15:04") != c.due {
			t.Errorf("%s: %v %v", c.p, start, due)
		}
		if n := nextDue(c.p, now, loc, 9); n.Format("2006-01-02 15:04") != c.next {
			t.Errorf("%s next: %v", c.p, n)
		}
		if l := PeriodLabel(c.p, start); l != c.label {
			t.Errorf("%s label %q", c.p, l)
		}
	}
	if l := PeriodLabel("week", time.Date(2026, 11, 30, 0, 0, 0, 0, loc)); l != "Nov 30 – Dec 6, 2026" {
		t.Errorf("label %q", l)
	}
	if l := PeriodLabel("week", time.Date(2025, 12, 29, 0, 0, 0, 0, loc)); l != "Dec 29, 2025 – Jan 4, 2026" {
		t.Errorf("label %q", l)
	}
}

func TestLinkFacets(t *testing.T) {
	text := "My 🎧 flashback\nhttps://music.example.com/recap?period=week&at=2026-11-23."
	f := linkFacets(text)
	if len(f) != 1 {
		t.Fatalf("facets %v", f)
	}
	idx := f[0]["index"].(map[string]int)
	if got := text[idx["byteStart"]:idx["byteEnd"]]; got != "https://music.example.com/recap?period=week&at=2026-11-23" {
		t.Fatalf("link %q", got)
	}
}

func TestTargetSettles(t *testing.T) {
	t0 := time.Unix(1000, 0)
	var tg target
	tg.setWant("A", false, t0)
	if ok, at := tg.due(t0, gapBluesky); ok || !at.Equal(t0.Add(settle)) {
		t.Fatalf("due at once: %v %v", ok, at)
	}
	if ok, _ := tg.due(t0.Add(settle), gapBluesky); !ok {
		t.Fatal("not due after settling")
	}
	tg.succeeded(t0.Add(settle), "A")
	tg.setWant("", true, t0.Add(20*time.Second))
	if ok, _ := tg.due(t0.Add(40*time.Second), gapBluesky); ok {
		t.Fatal("removed during a short pause")
	}
	tg.setWant("A", false, t0.Add(50*time.Second))
	if ok, at := tg.due(t0.Add(60*time.Second), gapBluesky); ok || !at.IsZero() {
		t.Fatal("rewrote the same line")
	}
}

func TestConfigValidate(t *testing.T) {
	c := defaults()
	c.Site = "https://music.example.com/"
	c.Bluesky.Periods = []string{"year", "week"}
	c.Bluesky.Cards = []string{"tracks", "overview"}
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	if c.Site != "music.example.com" || strings.Join(c.Bluesky.Periods, ",") != "week" || strings.Join(c.Bluesky.Cards, ",") != "overview" {
		t.Fatalf("%+v", c)
	}
	c.Bluesky.Periods = []string{"day"}
	if c.validate() == nil {
		t.Fatal("day accepted")
	}
	c = defaults()
	c.TZ = "Mars/Olympus"
	if c.validate() == nil {
		t.Fatal("bad tz accepted")
	}
}

func TestPostFlashback(t *testing.T) {
	f := &fakePDS{profile: map[string]any{}}
	srv := f.server(t)
	recap := `{"period":"week","from":"2026-11-23","to":"2026-11-29","totals":{"plays":42,"listened_ms":7200000},
		"top":{"artists":[{"name":"Kero Kero Bonito","plays":20}],"tracks":[{"name":"Flamingo","artist":"Kero Kero Bonito","plays":9}],"albums":[]}}`
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s := &Service{
		d: Deps{Now: func() time.Time { return now }, HTTP: srv.Client(),
			Recap: func(ctx context.Context, p, at string, loc *time.Location) ([]byte, error) { return []byte(recap), nil }},
		kv: testKV(t), wake: make(chan struct{}, 1), cfg: defaults(), flashTry: map[string]time.Time{},
		state: State{Posted: map[string]string{}},
	}
	s.cfg.Site = "music.example.com"
	s.cfg.Bluesky.Image = "cards"
	s.cfg.Bluesky.Cards = []string{"overview", "albums", "tracks"} // no albums in this recap
	s.bsky = &Bluesky{HTTP: srv.Client(), Entry: srv.URL, Identifier: "me.test", Password: "app-pw"}
	start, _ := lastPeriod("week", now, time.UTC, 9)
	rec, err := s.postFlashback(context.Background(), "week", start)
	if err != nil {
		t.Fatal(err)
	}
	if f.blobs != 2 || len(f.posts) != 1 {
		t.Fatalf("blobs %d posts %d", f.blobs, len(f.posts))
	}
	p := f.posts[0]
	if p["text"] != "My flashback for Nov 23 – 29, 2026 🎧\nhttps://music.example.com/flashback?at=2026-11-23&period=week" {
		t.Fatalf("text %q", p["text"])
	}
	imgs := p["embed"].(map[string]any)["images"].([]any)
	if len(imgs) != 2 || !strings.Contains(imgs[0].(map[string]any)["alt"].(string), "42 plays") {
		t.Fatalf("images %v", imgs)
	}
	if rec.URL != "https://bsky.app/profile/me.test/post/3abc" || s.state.Posted["week"] != "2026-11-23" {
		t.Fatalf("rec %+v posted %v", rec, s.state.Posted)
	}
	var saved State
	if err := s.kv.load(context.Background(), stateKey, &saved); err != nil || saved.LastPost == nil {
		t.Fatalf("state not saved: %v %+v", err, saved)
	}
	_ = card.W
}

func testKV(t *testing.T) kv {
	p, err := db.OpenPools(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { p.Close() })
	if err := db.Migrate(p.Write); err != nil {
		t.Fatal(err)
	}
	return kv{p.Read, p.Write}
}

// Cards drawn for a request (previews, posting now) load artwork through
// the app's router; the asking request's route context must not leak in.
func TestLoadLocalInsideRequest(t *testing.T) {
	art := chi.NewRouter()
	art.Get("/api/v1/art/{kind}/{id}", func(w http.ResponseWriter, r *http.Request) {
		img := image.NewRGBA(image.Rect(0, 0, 4, 4))
		png.Encode(w, img)
	})
	s := &Service{d: Deps{Local: art, BasePath: "/base", HTTP: http.DefaultClient}}
	var got image.Image
	outer := chi.NewRouter()
	outer.Route("/api/v1/admin/social", func(r chi.Router) { // as Mount does it
		r.Get("/preview", func(w http.ResponseWriter, r *http.Request) {
			got = s.load(r.Context())("/base/api/v1/art/release/2?v=1")
		})
	})
	outer.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/api/v1/admin/social/preview", nil))
	if got == nil {
		t.Fatal("artwork not loaded")
	}
}

const M = mark

func TestBlueskyToken(t *testing.T) {
	f := &fakePDS{profile: map[string]any{"$type": "app.bsky.actor.profile", "description": "hello\n{younithm}\nbye", "displayName": "Me"}}
	b := &Bluesky{Entry: f.server(t).URL, Identifier: "me.test", Password: "app-pw"}
	ctx := context.Background()
	desc := func() string { d, _ := f.profile["description"].(string); return d }

	if err := applyBluesky(ctx, b, DefaultBioTemplate, track("Kero Kero Bonito", "Flamingo"), false); err != nil {
		t.Fatal(err)
	}
	if desc() != "hello\n"+M+"🎧 Kero Kero Bonito – Flamingo"+M+"\nbye" || f.profile["displayName"] != "Me" {
		t.Fatalf("bio = %q", desc())
	}
	// Edited on Bluesky around the spot: the edit stays, the spot moves with it.
	f.profile["description"] = "new top\n" + desc() + " and more"
	if err := applyBluesky(ctx, b, DefaultBioTemplate, track("Utada", "First Love"), false); err != nil {
		t.Fatal(err)
	}
	if desc() != "new top\nhello\n"+M+"🎧 Utada – First Love"+M+"\nbye and more" {
		t.Fatalf("bio = %q", desc())
	}
	// Nothing playing: the line goes, only invisible characters stay.
	if err := applyBluesky(ctx, b, DefaultBioTemplate, nil, false); err != nil {
		t.Fatal(err)
	}
	if desc() != "new top\nhello"+M+brokeBefore+M+"\nbye and more" {
		t.Fatalf("idle bio = %q", desc())
	}
	// The token typed somewhere else wins; the old spot goes.
	f.profile["description"] = "{younithm} first\n" + desc()
	if err := applyBluesky(ctx, b, DefaultBioTemplate, track("A", "B"), false); err != nil {
		t.Fatal(err)
	}
	if desc() != M+"🎧 A – B"+M+" first\nnew top\nhello\nbye and more" {
		t.Fatalf("moved bio = %q", desc())
	}
	// Disconnecting takes it out, marks and all.
	if err := applyBluesky(ctx, b, DefaultBioTemplate, nil, true); err != nil || strings.Contains(desc(), M) {
		t.Fatalf("remove: %v %q", err, desc())
	}
	// No token, no marks: nothing is written.
	n := len(f.swaps)
	if err := applyBluesky(ctx, b, DefaultBioTemplate, track("A", "B"), false); err != errNoSpot || len(f.swaps) != n {
		t.Fatalf("err = %v, writes %d", err, len(f.swaps)-n)
	}
}

func TestSpotCollapses(t *testing.T) {
	song := track("A", "B")
	put := func(s string, tr *Song) string {
		t.Helper()
		out, err := place(s, "{title}", tr, bioMax, false)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	p := M + "B" + M
	for _, c := range []struct{ bio, playing, idle string }{
		{"a\n{younithm}\nb", "a\n" + p + "\nb", "a" + M + brokeBefore + M + "\nb"},
		{"{younithm}\nb", p + "\nb", M + brokeAfter + M + "b"},
		{"a\n{younithm}", "a\n" + p, "a" + M + brokeBefore + M},
		{"a\n\n{younithm}", "a\n\n" + p, "a\n" + M + brokeBefore + M},
		{"a\r\n{younithm}\r\nb", "a\r\n" + p + "\r\nb", "a" + M + brokeBefore + M + "\r\nb"},
		{"{younithm}", p, M + M},
		{"a {younithm}\nb", "a " + p + "\nb", "a " + M + M + "\nb"},
	} {
		idle := put(c.bio, nil)
		if idle != c.idle || put(idle, nil) != idle {
			t.Errorf("%q idle = %q, again %q", c.bio, idle, put(idle, nil))
		}
		want := strings.ReplaceAll(c.playing, "a\r\n"+M, "a\n"+M) // a restored break is plain
		if got := put(idle, song); got != want {
			t.Errorf("%q resumed = %q", c.bio, got)
		}
		if got := put(c.bio, song); got != c.playing || put(got, nil) != c.idle {
			t.Errorf("%q playing = %q, then %q", c.bio, got, put(got, nil))
		}
	}
	// Disconnecting leaves no empty line.
	for _, s := range []string{"a\n" + p + "\nb", "a" + M + brokeBefore + M + "\nb"} {
		if got, err := place(s, "", nil, bioMax, true); err != nil || got != "a\nb" {
			t.Errorf("remove %q: %q %v", s, got, err)
		}
	}
}

func TestBlueskyTokenFits(t *testing.T) {
	f := &fakePDS{profile: map[string]any{"description": strings.Repeat("a", 200) + "{younithm}"}}
	b := &Bluesky{Entry: f.server(t).URL, Identifier: "me.test", Password: "app-pw"}
	if err := applyBluesky(context.Background(), b, DefaultBioTemplate, track(strings.Repeat("Artist ", 10), strings.Repeat("Title ", 20)), false); err != nil {
		t.Fatal(err)
	}
	d := f.profile["description"].(string)
	if n := len([]rune(d)); n > bioMax || !strings.Contains(d, "…") {
		t.Fatalf("%d runes: %q", n, d)
	}
}

func TestFediverseToken(t *testing.T) {
	f := &fakeMastodon{note: "just a bio", fields: []Field{{"Site", "https://x"}, {"Listening", "{younithm}"}, {"Pronouns", "they/them"}}, max: 4}
	m := &Mastodon{Instance: f.server(t).URL, Token: "tok"}
	ctx := context.Background()
	if err := applyFediverse(ctx, m, "{artist} – {title}", track("A", "B"), false); err != nil {
		t.Fatal(err)
	}
	if f.fields[1] != (Field{"Listening", M + "A – B" + M}) || len(f.fields) != 3 || f.note != "just a bio" {
		t.Fatalf("fields = %q note %q", f.fields, f.note)
	}
	if err := applyFediverse(ctx, m, "{artist} – {title}", nil, false); err != nil || f.fields[1].Value != M+M {
		t.Fatalf("idle: %v %q", err, f.fields[1].Value)
	}
	w := f.writes
	if err := applyFediverse(ctx, m, "{artist} – {title}", nil, false); err != nil || f.writes != w {
		t.Fatalf("no-op wrote: %v", err)
	}
	// In the bio instead.
	f.note, f.fields = "hi {younithm} there", []Field{{"Site", "https://x"}}
	if err := applyFediverse(ctx, m, "{artist} – {title}", track("C", "D"), false); err != nil || f.note != "hi "+M+"C – D"+M+" there" {
		t.Fatalf("note: %v %q", err, f.note)
	}
	f.note = "nothing here"
	if err := applyFediverse(ctx, m, "{artist} – {title}", track("C", "D"), false); err != errNoSpot {
		t.Fatalf("err = %v", err)
	}
	if _, err := (&Mastodon{Instance: m.Instance, Token: "bad"}).Verify(ctx); err != ErrToken {
		t.Fatalf("bad token: %v", err)
	}
}

func TestNoSpotRetriesSoon(t *testing.T) {
	t0 := time.Unix(5000, 0)
	var tg target
	tg.failed(t0, errNoSpot)
	if !tg.noSpot || tg.err != "" || !tg.retryAt.Equal(t0.Add(time.Minute)) {
		t.Fatalf("%+v", tg)
	}
}

func TestPostFlashbackGrid(t *testing.T) {
	f := &fakePDS{profile: map[string]any{}}
	srv := f.server(t)
	recap := `{"period":"month","from":"2026-11-01","to":"2026-11-30","totals":{"plays":42,"listened_ms":7200000},
		"top":{"artists":[{"name":"Kero Kero Bonito","plays":20}],"tracks":[],"albums":[{"name":"Bonito Generation","artist":"Kero Kero Bonito","plays":12}]}}`
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s := &Service{
		d: Deps{Now: func() time.Time { return now }, HTTP: srv.Client(),
			Recap: func(ctx context.Context, p, at string, loc *time.Location) ([]byte, error) { return []byte(recap), nil }},
		kv: testKV(t), wake: make(chan struct{}, 1), cfg: defaults(), flashTry: map[string]time.Time{},
		state: State{Posted: map[string]string{}},
	}
	s.cfg.Bluesky.Grid = card.Grid{Kind: "albums", Size: 4, Captions: "list"}
	s.bsky = &Bluesky{HTTP: srv.Client(), Entry: srv.URL, Identifier: "me.test", Password: "app-pw"}
	start, _ := lastPeriod("month", now, time.UTC, 9)
	if _, err := s.postFlashback(context.Background(), "month", start); err != nil {
		t.Fatal(err)
	}
	imgs := f.posts[0]["embed"].(map[string]any)["images"].([]any)
	im := imgs[0].(map[string]any)
	ar := im["aspectRatio"].(map[string]any)
	if f.blobs != 1 || len(imgs) != 1 || ar["width"].(float64) != 1920 || ar["height"].(float64) != 1080 ||
		!strings.HasPrefix(im["alt"].(string), "Top albums, November 2026: 1. Bonito Generation") {
		t.Fatalf("blobs %d image %v", f.blobs, im)
	}
}

func TestFlashbacksOffPostsNothing(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	called := false
	s := &Service{
		d:  Deps{Now: func() time.Time { return now }, Recap: func(context.Context, string, string, *time.Location) ([]byte, error) { called = true; return nil, nil }},
		kv: testKV(t), cfg: defaults(), flashTry: map[string]time.Time{}, state: State{Posted: map[string]string{}},
		bsky: &Bluesky{},
	}
	s.cfg.Bluesky.Periods = []string{"week"}
	s.cfg.Bluesky.EnabledAt = map[string]time.Time{"week": now.AddDate(0, 0, -30)}
	s.flashbacks(context.Background())
	if called {
		t.Fatal("posted with flashbacks off")
	}
}

func TestIdleText(t *testing.T) {
	playing, last := track("A", "Now"), track("B", "Before")
	custom := Idle{Custom: true, Template: "Last: {artist} – {title}"}
	if w := show(true, "{title}", custom, playing, last); w.track != playing || w.idle || w.key() != "Now" {
		t.Fatalf("playing: %+v", w)
	}
	w := show(true, "{title}", custom, nil, last)
	if w.track != last || !w.idle || w.key() != "idle\x00Last: B – Before" {
		t.Fatalf("idle custom: %+v %q", w, w.key())
	}
	if w := show(true, "{title}", Idle{Template: custom.Template}, nil, last); w.track != nil || !w.idle || w.key() != "" {
		t.Fatalf("idle nothing: %+v", w)
	}
	if w := show(false, "{title}", custom, playing, last); w.track != nil {
		t.Fatalf("off: %+v", w)
	}
	// Going idle waits out the gap between songs, custom text or not.
	var tg target
	t0 := time.Unix(1000, 0)
	tg.applied = "Now"
	tg.setWant(w.key(), true, t0)
	tg.setWant(show(true, "{title}", custom, nil, last).key(), true, t0)
	if ok, at := tg.due(t0.Add(time.Minute), 0); ok || !at.Equal(t0.Add(settleRemove)) {
		t.Fatalf("due early: %v %v", ok, at)
	}
}

func TestOnePeriodOneCard(t *testing.T) {
	c := defaults()
	c.Bluesky.Periods = []string{"year", "week"}
	c.Bluesky.Cards = []string{"tracks", "overview"}
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	if len(c.Bluesky.Periods) != 1 || c.Bluesky.Periods[0] != "week" || len(c.Bluesky.Cards) != 1 || c.Bluesky.Cards[0] != "overview" {
		t.Fatalf("%v %v", c.Bluesky.Periods, c.Bluesky.Cards)
	}
	c.Bluesky.Periods, c.Bluesky.Cards = nil, nil
	if err := c.validate(); err != nil || c.Bluesky.Periods[0] != "month" || c.Bluesky.Cards[0] != "overview" {
		t.Fatalf("%v %v %v", err, c.Bluesky.Periods, c.Bluesky.Cards)
	}
}

func TestPreviewPost(t *testing.T) {
	f := &fakePDS{profile: map[string]any{"displayName": "Uni", "avatar": map[string]any{"ref": map[string]any{"$link": "bafkcid"}}}}
	srv := f.server(t)
	full := `{"period":"month","from":"2026-11-01","to":"2026-11-30","totals":{"plays":42,"listened_ms":7200000},
		"top":{"artists":[{"name":"Kero Kero Bonito","plays":20}],"tracks":[],"albums":[{"name":"Bonito Generation","artist":"Kero Kero Bonito","plays":12}]}}`
	empty := `{"period":"week","totals":{"plays":0},"top":{"artists":[],"tracks":[],"albums":[]}}`
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	s := &Service{
		d: Deps{Now: func() time.Time { return now }, HTTP: srv.Client(),
			Recap: func(ctx context.Context, p, at string, loc *time.Location) ([]byte, error) {
				if p == "week" {
					return []byte(empty), nil
				}
				return []byte(full), nil
			}},
		kv: testKV(t), wake: make(chan struct{}, 1), cfg: defaults(), flashTry: map[string]time.Time{},
		state: State{Posted: map[string]string{}},
	}
	s.cfg.Bluesky.Handle = "me.test"
	s.bsky = &Bluesky{HTTP: srv.Client(), Entry: srv.URL, Identifier: "me.test", Password: "app-pw"}
	q := url.Values{"periods": {"week,month"}, "text": {"Top: {top_album} {link}"}, "site": {"music.example.com"}, "captions": {"list"}}
	rec := httptest.NewRecorder()
	s.previewPost(rec, httptest.NewRequest("GET", "/preview/post?"+q.Encode(), nil))
	var got struct {
		Period, Label, Text, Alt, Handle, Name, Avatar string
		Width, Height                                  int
	}
	json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != 200 || got.Period != "month" || got.Label != "November 2026" || got.Width != 1920 ||
		got.Text != "Top: Bonito Generation https://music.example.com/flashback?at=2026-11-01&period=month" ||
		got.Name != "Uni" || got.Handle != "me.test" || !strings.HasSuffix(got.Avatar, "/bafkcid@jpeg") {
		t.Fatalf("%d %+v", rec.Code, got)
	}
	rec = httptest.NewRecorder()
	s.previewPost(rec, httptest.NewRequest("GET", "/preview/post?periods=week", nil))
	if rec.Code != 404 {
		t.Fatalf("empty: %d", rec.Code)
	}
}

func TestShowURLOnlyHidesImageURL(t *testing.T) {
	s := &Service{}
	c := defaults()
	c.Site = "music.example.com"
	if o := s.cardOpts(context.Background(), c, "x"); o.Link != "music.example.com" {
		t.Fatalf("shown: %q", o.Link)
	}
	c.ShowURL = false
	if o := s.cardOpts(context.Background(), c, "x"); o.Link != "" {
		t.Fatalf("hidden: %q", o.Link)
	}
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	if got := postText("{link}", card.Recap{}, "x", recapLink(c.Site, "month", start)); got == "" {
		t.Fatal("link gone with the URL hidden")
	}
}

func TestArtistTags(t *testing.T) {
	s := Song{Artist: "DECO*27", Artists: "DECO*27 feat. echo", Title: "Counselor"}
	if got := fill("{artist} | {artists} – {title}", s); got != "DECO*27 | DECO*27 feat. echo – Counselor" {
		t.Fatalf("%q", got)
	}
	svc := &Service{d: Deps{PrimaryArtist: func(_ context.Context, id int64) (string, error) {
		if id == 7 {
			return "DECO*27", nil
		}
		return "", nil
	}}}
	got := svc.song(context.Background(), &ingest.NowPlayingTrack{Artist: "DECO*27, echo", Title: "Counselor", RecordingID: 7})
	if got.Artist != "DECO*27" || got.Artists != "DECO*27, echo" {
		t.Fatalf("matched: %+v", got)
	}
	// Not in the library: the artist is left as the player sent it.
	got = svc.song(context.Background(), &ingest.NowPlayingTrack{Artist: "A, B", Title: "T"})
	if got.Artist != "A, B" || got.Artists != "A, B" {
		t.Fatalf("unmatched: %+v", got)
	}
}
