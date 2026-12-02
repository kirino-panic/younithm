package social

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	_ "golang.org/x/image/webp"

	"younithm/internal/ingest"
	"younithm/internal/secrets"
	"younithm/internal/sitesettings"
	"younithm/internal/social/card"
)

// Deps are what the service reads from the rest of the app.
type Deps struct {
	Read, Write *sql.DB
	Secrets     *secrets.Store
	Site        *sitesettings.Store
	NowPlaying  *ingest.NowPlaying
	// Recap returns the recap JSON for period ("week", "month", "year")
	// starting at at (YYYY-MM-DD) in loc.
	Recap func(ctx context.Context, period, at string, loc *time.Location) ([]byte, error)
	// LastPlayed is the newest scrobble, nil when there is none.
	LastPlayed func(ctx context.Context) (*Song, error)
	// PrimaryArtist is a library track's first credited artist.
	PrimaryArtist func(ctx context.Context, recordingID int64) (string, error)
	// Local serves this app's own URLs (artwork, the avatar), base path
	// already removed; BasePath is that prefix.
	Local    http.Handler
	BasePath string
	HTTP     *http.Client
	Now      func() time.Time
}

// Service runs the social features.
type Service struct {
	d    Deps
	kv   kv
	wake chan struct{}

	mu        sync.Mutex
	cfg       Config
	state     State
	bsky      *Bluesky  // nil when not connected
	fedi      *Mastodon // nil when not connected
	tBsky     target
	tFedi     target
	flashErr  string
	flashAt   time.Time
	flashTry  map[string]time.Time // period -> last failed attempt
	postingMu sync.Mutex
}

// New loads the stored settings and accounts.
func New(ctx context.Context, d Deps) (*Service, error) {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.HTTP == nil {
		d.HTTP = &http.Client{Timeout: 30 * time.Second}
	}
	s := &Service{d: d, kv: kv{d.Read, d.Write}, wake: make(chan struct{}, 1), cfg: defaults(), flashTry: map[string]time.Time{}}
	if err := s.kv.load(ctx, configKey, &s.cfg); err != nil {
		return nil, err
	}
	if err := s.kv.load(ctx, stateKey, &s.state); err != nil {
		return nil, err
	}
	if s.state.Posted == nil {
		s.state.Posted = map[string]string{}
	}
	if s.cfg.Bluesky.Handle != "" {
		if pw, err := d.Secrets.Get(ctx, secretBlueskyPassword); err == nil {
			s.bsky = &Bluesky{HTTP: d.HTTP, Entry: s.cfg.Bluesky.PDS, Identifier: s.cfg.Bluesky.Handle, Password: pw}
		}
	}
	if s.cfg.Fediverse.Instance != "" {
		if tok, err := d.Secrets.Get(ctx, secretFediverseToken); err == nil {
			s.fedi = &Mastodon{HTTP: d.HTTP, Instance: s.cfg.Fediverse.Instance, Token: tok}
		}
	}
	// What the profiles hold now, as far as is known. Now-playing starts
	// empty after a restart; the scrobbler soon sends it again, so a line
	// left from before waits out the usual pause before it goes.
	s.tBsky = s.freshBluesky()
	s.tFedi = s.freshFediverse()
	return s, nil
}

// What a profile's spot holds isn't known until it is written once.
func (s *Service) freshBluesky() target   { return target{applied: unknown, wantSince: s.d.Now()} }
func (s *Service) freshFediverse() target { return target{applied: unknown, wantSince: s.d.Now()} }

func (s *Service) poke() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

func (s *Service) saveState(ctx context.Context) {
	s.mu.Lock()
	st := s.state
	s.mu.Unlock()
	if err := s.kv.save(ctx, stateKey, st); err != nil {
		log.Printf("social: saving state: %v", err)
	}
}

// Run follows now-playing and the flashback schedule until ctx ends.
func (s *Service) Run(ctx context.Context) {
	var npCh <-chan struct{}
	if s.d.NowPlaying != nil {
		ch, cancel := s.d.NowPlaying.Subscribe()
		defer cancel()
		npCh = ch
	}
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	var timer *time.Timer
	var timerC <-chan time.Time
	lastFlash := time.Time{}
	for {
		now := s.d.Now()
		if now.Sub(lastFlash) >= 5*time.Minute {
			lastFlash = now
			s.flashbacks(ctx)
		}
		next := s.syncProfiles(ctx)
		if timer != nil {
			timer.Stop()
			timer, timerC = nil, nil
		}
		if !next.IsZero() {
			timer = time.NewTimer(max(time.Second, next.Sub(s.d.Now())))
			timerC = timer.C
		}
		select {
		case <-ctx.Done():
			return
		case <-npCh:
		case <-s.wake:
			lastFlash = time.Time{}
		case <-tick.C:
		case <-timerC:
		}
	}
}

// current is the track to show: nothing when idle or when it's the debug
// switch's made-up one.
func (s *Service) current() *ingest.NowPlayingTrack {
	if s.d.NowPlaying == nil {
		return nil
	}
	v := s.d.NowPlaying.Get(1)
	if !v.Playing || v.Track == nil || v.Source == "debug" {
		return nil
	}
	t := *v.Track
	return &t
}

// song names t for profile text, with its primary artist when the library
// knows the track; otherwise the artist stays as the player sent it.
func (s *Service) song(ctx context.Context, t *ingest.NowPlayingTrack) *Song {
	if t == nil {
		return nil
	}
	out := &Song{Artist: t.Artist, Artists: t.Artist, Title: t.Title, Album: t.Album}
	if t.RecordingID != 0 && s.d.PrimaryArtist != nil {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		if a, err := s.d.PrimaryArtist(c, t.RecordingID); err == nil && a != "" {
			out.Artist = a
		} else if err != nil {
			log.Printf("social: primary artist: %v", err)
		}
		cancel()
	}
	return out
}

// syncProfiles writes now-playing where it is due and returns when to
// look again (zero for no need).
func (s *Service) syncProfiles(ctx context.Context) time.Time {
	now := s.d.Now()
	t := s.song(ctx, s.current())
	s.mu.Lock()
	cfg, bsky, fedi := s.cfg, s.bsky, s.fedi
	s.mu.Unlock()
	// The last track is looked up only when an idle text needs it.
	var last *Song
	if t == nil && s.d.LastPlayed != nil &&
		((bsky != nil && cfg.Bluesky.NowPlaying && cfg.Bluesky.Idle.Custom) || (fedi != nil && cfg.Fediverse.NowPlaying && cfg.Fediverse.Idle.Custom)) {
		c, cancel := context.WithTimeout(ctx, 5*time.Second)
		var err error
		if last, err = s.d.LastPlayed(c); err != nil {
			log.Printf("social: last played: %v", err)
		}
		cancel()
	}
	bs := show(cfg.Bluesky.NowPlaying, cfg.Bluesky.Template, cfg.Bluesky.Idle, t, last)
	fs := show(cfg.Fediverse.NowPlaying, cfg.Fediverse.Template, cfg.Fediverse.Idle, t, last)

	s.mu.Lock()
	doB, atB := false, time.Time{}
	if bsky != nil {
		s.tBsky.setWant(bs.key(), bs.idle, now)
		doB, atB = s.tBsky.due(now, gapBluesky)
	}
	doF, atF := false, time.Time{}
	if fedi != nil {
		s.tFedi.setWant(fs.key(), fs.idle, now)
		doF, atF = s.tFedi.due(now, gapFediverse)
	}
	wantB, wantF := s.tBsky.want, s.tFedi.want
	s.mu.Unlock()

	if doB {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := applyBluesky(c, bsky, bs.tmpl, bs.track, false)
		cancel()
		s.mu.Lock()
		if err != nil {
			s.tBsky.failed(now, err)
			atB = s.tBsky.retryAt
			if !errors.Is(err, errNoSpot) {
				log.Printf("social: bluesky bio: %v", err)
			}
		} else {
			s.tBsky.succeeded(now, wantB)
		}
		s.mu.Unlock()
	}
	if doF {
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		err := applyFediverse(c, fedi, fs.tmpl, fs.track, false)
		cancel()
		s.mu.Lock()
		if err != nil {
			s.tFedi.failed(now, err)
			atF = s.tFedi.retryAt
			if !errors.Is(err, errNoSpot) {
				log.Printf("social: fediverse profile: %v", err)
			}
		} else {
			s.tFedi.succeeded(now, wantF)
		}
		s.mu.Unlock()
	}
	switch {
	case atB.IsZero():
		return atF
	case atF.IsZero() || atB.Before(atF):
		return atB
	}
	return atF
}

// shown is what a profile spot should hold: tmpl filled in with track,
// or nothing when track is nil.
type shown struct {
	tmpl  string
	track *Song
	idle  bool
}

func show(on bool, tmpl string, idle Idle, playing, last *Song) shown {
	switch {
	case !on:
		return shown{}
	case playing != nil:
		return shown{tmpl: tmpl, track: playing}
	case idle.Custom && last != nil:
		return shown{tmpl: idle.Template, track: last, idle: true}
	}
	return shown{idle: true}
}

// key tells one wanted text from another.
func (w shown) key() string {
	if w.track == nil {
		return ""
	}
	k := fill(w.tmpl, *w.track)
	if w.idle {
		k = "idle\x00" + k
	}
	return k
}

// ---------- Flashbacks ----------

// lastPeriod is the newest finished period of kind p at now in loc: its
// first day, and when its post is due (hour o'clock on the day after it).
func lastPeriod(p string, now time.Time, loc *time.Location, hour int) (start time.Time, due time.Time) {
	n := now.In(loc)
	y, m, d := n.Date()
	var cur time.Time
	switch p {
	case "week":
		wd := (int(n.Weekday()) + 6) % 7 // days since Monday
		cur = time.Date(y, m, d-wd, 0, 0, 0, 0, loc)
		start = time.Date(y, m, d-wd-7, 0, 0, 0, 0, loc)
	case "month":
		cur = time.Date(y, m, 1, 0, 0, 0, 0, loc)
		start = time.Date(y, m-1, 1, 0, 0, 0, 0, loc)
	default:
		cur = time.Date(y, 1, 1, 0, 0, 0, 0, loc)
		start = time.Date(y-1, 1, 1, 0, 0, 0, 0, loc)
	}
	cy, cm, cd := cur.Date()
	return start, time.Date(cy, cm, cd, hour, 0, 0, 0, loc)
}

// nextDue is when the next post for p goes out after now.
func nextDue(p string, now time.Time, loc *time.Location, hour int) time.Time {
	_, due := lastPeriod(p, now, loc, hour)
	if due.After(now) {
		return due
	}
	y, m, d := due.Date()
	switch p {
	case "week":
		return time.Date(y, m, d+7, hour, 0, 0, 0, loc)
	case "month":
		return time.Date(y, m+1, 1, hour, 0, 0, 0, loc)
	}
	return time.Date(y+1, 1, 1, hour, 0, 0, 0, loc)
}

// PeriodLabel names a period on cards and in posts.
func PeriodLabel(p string, start time.Time) string {
	switch p {
	case "month":
		return start.Format("January 2006")
	case "year":
		return start.Format("2006")
	}
	end := start.AddDate(0, 0, 6)
	switch {
	case start.Year() != end.Year():
		return start.Format("Jan 2, 2006") + " – " + end.Format("Jan 2, 2006")
	case start.Month() != end.Month():
		return start.Format("Jan 2") + " – " + end.Format("Jan 2, 2006")
	}
	return start.Format("Jan 2") + " – " + end.Format("2, 2006")
}

// Late posts still go out for two days; after that the period is skipped.
const lateLimit = 48 * time.Hour

// flashbacks posts every period that is due.
func (s *Service) flashbacks(ctx context.Context) {
	s.mu.Lock()
	cfg, connected := s.cfg, s.bsky != nil
	s.mu.Unlock()
	if !connected || !cfg.Bluesky.Flashbacks {
		return
	}
	now := s.d.Now()
	loc := cfg.location()
	for _, p := range cfg.Bluesky.Periods {
		start, due := lastPeriod(p, now, loc, cfg.Bluesky.Hour)
		key := start.Format("2006-01-02")
		s.mu.Lock()
		done := s.state.Posted[p] == key
		tried := s.flashTry[p]
		s.mu.Unlock()
		if done || now.Before(due) {
			continue
		}
		if on := cfg.Bluesky.EnabledAt[p]; due.Before(on) || now.Sub(due) > lateLimit {
			s.markPosted(ctx, p, key, nil) // switched on after it was due, or too late: skip it
			continue
		}
		if !tried.IsZero() && now.Sub(tried) < 30*time.Minute {
			continue
		}
		if _, err := s.postFlashback(ctx, p, start); err != nil && !errors.Is(err, errNoListens) {
			s.mu.Lock()
			s.flashTry[p] = now
			s.flashErr, s.flashAt = err.Error(), now
			s.mu.Unlock()
			log.Printf("social: flashback %s %s: %v", p, key, err)
		}
	}
}

func (s *Service) markPosted(ctx context.Context, p, key string, rec *PostRecord) {
	s.mu.Lock()
	s.state.Posted[p] = key
	if rec != nil {
		s.state.LastPost = rec
	}
	delete(s.flashTry, p)
	s.mu.Unlock()
	s.saveState(ctx)
}

var errNoListens = errors.New("no listens in that period")

// recap loads and decodes the recap for period p starting at start.
func (s *Service) recap(ctx context.Context, p string, start time.Time) (card.Recap, error) {
	var r card.Recap
	raw, err := s.d.Recap(ctx, p, start.Format("2006-01-02"), start.Location())
	if err != nil {
		return r, err
	}
	err = json.Unmarshal(raw, &r)
	return r, err
}

// cardOpts are the owner's name, avatar and link, as the share sheet shows them.
func (s *Service) cardOpts(ctx context.Context, cfg Config, label string) card.Opts {
	o := card.Opts{Palette: cfg.palette(), Period: label}
	if cfg.ShowURL {
		o.Link = cfg.Site
	}
	if s.d.Site != nil {
		if p, err := s.d.Site.Profile(ctx); err == nil {
			o.Name, o.Avatar = p.DisplayName, p.Avatar
		}
	}
	return o
}

// load fetches an image by the URL a recap or profile gives: this app's own
// through Local, others over HTTP.
func (s *Service) load(ctx context.Context) card.Loader {
	return func(src string) image.Image {
		var body io.Reader
		if strings.HasPrefix(src, "http://") || strings.HasPrefix(src, "https://") {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
			if err != nil {
				return nil
			}
			res, err := s.d.HTTP.Do(req)
			if err != nil {
				return nil
			}
			defer res.Body.Close()
			if res.StatusCode != 200 {
				return nil
			}
			body = io.LimitReader(res.Body, 20<<20)
		} else if s.d.Local != nil {
			u, err := url.Parse(src)
			if err != nil {
				return nil
			}
			u.Path = strings.TrimPrefix(u.Path, s.d.BasePath)
			// A fresh route context: one from the request that asked for the
			// card would send this one down the wrong path.
			req := httptest.NewRequestWithContext(context.WithValue(ctx, chi.RouteCtxKey, nil), http.MethodGet, u.RequestURI(), nil)
			rec := httptest.NewRecorder()
			s.d.Local.ServeHTTP(rec, req)
			if rec.Code != 200 {
				return nil
			}
			body = rec.Body
		} else {
			return nil
		}
		img, _, err := image.Decode(body)
		if err != nil {
			return nil
		}
		return img
	}
}

// picture is an image a post attaches.
type picture struct {
	img image.Image
	alt string
}

// pictures draws what a post of r attaches: the grid, or the chosen cards
// that r has something for.
func (s *Service) pictures(ctx context.Context, cfg Config, r card.Recap, label string) []picture {
	opts := s.cardOpts(ctx, cfg, label)
	load := s.load(ctx)
	b := cfg.Bluesky
	if b.Image != "cards" {
		if _, kind := card.GridItems(r, b.Grid); kind == "" {
			return nil
		}
		return []picture{{card.DrawGrid(r, opts, b.Grid, load), card.GridAlt(r, b.Grid, label)}}
	}
	var out []picture
	have := card.Variants(r)
	for _, name := range b.Cards {
		v := card.Variant(name)
		if slices.Contains(have, v) && len(out) < 4 {
			out = append(out, picture{card.Draw(v, r, opts, load), card.Alt(v, r, label)})
		}
	}
	return out
}

// pictureInfo describes a post's first image without drawing it; ok is
// false when r has nothing to show.
func pictureInfo(cfg Config, r card.Recap, label string) (alt string, w, h int, ok bool) {
	b := cfg.Bluesky
	if b.Image != "cards" {
		if _, kind := card.GridItems(r, b.Grid); kind == "" {
			return "", 0, 0, false
		}
		w, h = card.GridSize(b.Grid)
		return card.GridAlt(r, b.Grid, label), w, h, true
	}
	have := card.Variants(r)
	for _, name := range b.Cards {
		if v := card.Variant(name); slices.Contains(have, v) {
			return card.Alt(v, r, label), card.W, card.H, true
		}
	}
	return "", 0, 0, false
}

// Render draws image i of a post for the newest finished period p, for
// previews, with cfg (the settings being edited) in place of the saved ones.
func (s *Service) Render(ctx context.Context, p string, cfg Config, i int) (image.Image, error) {
	start, _ := lastPeriod(p, s.d.Now(), cfg.location(), cfg.Bluesky.Hour)
	r, err := s.recap(ctx, p, start)
	if err != nil {
		return nil, err
	}
	pics := s.pictures(ctx, cfg, r, PeriodLabel(p, start))
	if i < 0 || i >= len(pics) {
		return nil, errNoPicture
	}
	return pics[i].img, nil
}

var errNoPicture = errors.New("nothing to draw for that period")

// jpegUnder encodes img as a JPEG of at most limit bytes.
func jpegUnder(img image.Image, limit int) ([]byte, error) {
	for _, q := range []int{92, 85, 78, 70, 60, 50} {
		var b bytes.Buffer
		if err := jpeg.Encode(&b, img, &jpeg.Options{Quality: q}); err != nil {
			return nil, err
		}
		if b.Len() <= limit {
			return b.Bytes(), nil
		}
	}
	return nil, errors.New("card image too large to upload")
}

// Bluesky takes images up to 1,000,000 bytes.
const blobLimit = 976_000

// postText fills the post template.
func postText(tmpl string, r card.Recap, label, link string) string {
	top := func(xs []card.Item) string {
		if len(xs) == 0 {
			return ""
		}
		return xs[0].Name
	}
	s := strings.NewReplacer(
		"{period}", label, "{plays}", card.Plays(r.Totals.Plays), "{minutes}", card.FmtNum(card.Minutes(r)),
		"{top_artist}", top(r.Top.Artists), "{top_track}", top(r.Top.Tracks), "{top_album}", top(r.Top.Albums),
		"{link}", link,
	).Replace(tmpl)
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	s = strings.TrimSpace(strings.Join(lines, "\n"))
	if r := []rune(s); len(r) > 300 {
		s = string(r[:299]) + "…"
	}
	return s
}

// recapLink is the public Flashback page for a period.
func recapLink(site, p string, start time.Time) string {
	if site == "" {
		return ""
	}
	return "https://" + site + "/flashback?" + url.Values{"period": {p}, "at": {start.Format("2006-01-02")}}.Encode()
}

// postFlashback posts period p starting at start and records it.
func (s *Service) postFlashback(ctx context.Context, p string, start time.Time) (*PostRecord, error) {
	s.postingMu.Lock()
	defer s.postingMu.Unlock()
	s.mu.Lock()
	cfg, bsky := s.cfg, s.bsky
	s.mu.Unlock()
	if bsky == nil {
		return nil, errors.New("bluesky isn't connected")
	}
	key := start.Format("2006-01-02")
	r, err := s.recap(ctx, p, start)
	if err != nil {
		return nil, err
	}
	if r.Totals.Plays == 0 {
		s.markPosted(ctx, p, key, nil)
		return nil, errNoListens
	}
	label := PeriodLabel(p, start)
	var imgs []PostImage
	for i, pic := range s.pictures(ctx, cfg, r, label) {
		data, err := jpegUnder(pic.img, blobLimit)
		if err != nil {
			return nil, err
		}
		ref, err := bsky.UploadBlob(ctx, data, "image/jpeg")
		if err != nil {
			return nil, fmt.Errorf("uploading image %d: %w", i+1, err)
		}
		b := pic.img.Bounds()
		imgs = append(imgs, PostImage{Blob: ref, Alt: pic.alt, Width: b.Dx(), Height: b.Dy()})
	}
	text := postText(cfg.Bluesky.Text, r, label, recapLink(cfg.Site, p, start))
	if text == "" && len(imgs) == 0 {
		return nil, errors.New("the post has no text and no image")
	}
	uri, err := bsky.Post(ctx, text, imgs, s.d.Now())
	if err != nil {
		return nil, err
	}
	handle, _ := bsky.Account()
	rec := &PostRecord{Period: p, Label: label, URL: PostURL(uri, handle), At: s.d.Now()}
	s.markPosted(ctx, p, key, rec)
	s.mu.Lock()
	s.flashErr = ""
	s.mu.Unlock()
	return rec, nil
}
