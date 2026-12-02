package social

import (
	"context"
	"encoding/json"
	"errors"
	"image/png"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"younithm/internal/social/card"
)

// Mount registers the admin endpoints. Connecting an account also needs a
// recent password (stepUp).
//
//	GET    /api/v1/admin/social                   settings and status
//	PUT    /api/v1/admin/social                   settings
//	POST   /api/v1/admin/social/bluesky           {"handle","app_password","pds"}  connect
//	DELETE /api/v1/admin/social/bluesky           disconnect (removes the bio line first)
//	POST   /api/v1/admin/social/fediverse         {"instance","token"}             connect
//	DELETE /api/v1/admin/social/fediverse         disconnect (removes the field first)
//	GET    /api/v1/admin/social/preview?period=&i=&image=…  PNG of a post's image i
//	GET    /api/v1/admin/social/preview/post?periods=&text=&site=&image=…  the post, as JSON
//	POST   /api/v1/admin/social/post              {"period"}  post the newest finished one now
func (s *Service) Mount(r chi.Router, session, stepUp func(http.Handler) http.Handler) {
	r.Route("/api/v1/admin/social", func(r chi.Router) {
		r.Use(session)
		r.Get("/", s.getStatus)
		r.Put("/", s.putConfig)
		r.Get("/preview", s.preview)
		r.Get("/preview/post", s.previewPost)
		r.Post("/post", s.postNow)
		r.Group(func(r chi.Router) {
			r.Use(stepUp)
			r.Post("/bluesky", s.connectBluesky)
			r.Post("/fediverse", s.connectFediverse)
		})
		r.Delete("/bluesky", s.disconnectBluesky)
		r.Delete("/fediverse", s.disconnectFediverse)
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]string{"error": code, "message": msg})
}

type scheduled struct {
	Period string    `json:"period"`
	Label  string    `json:"label"` // the period that will post
	Due    time.Time `json:"due"`
}

type statusJSON struct {
	Config  Config `json:"config"`
	Bluesky struct {
		Connected bool        `json:"connected"`
		Handle    string      `json:"handle,omitempty"`
		NoSpot    bool        `json:"no_spot"` // now-playing is on but the bio has no {younithm}
		Error     string      `json:"error,omitempty"`
		PostError string      `json:"post_error,omitempty"`
		LastPost  *PostRecord `json:"last_post,omitempty"`
		Next      []scheduled `json:"next"`
		Latest    []scheduled `json:"latest"` // the newest finished period of each enabled kind, for posting now
	} `json:"bluesky"`
	Fediverse struct {
		Connected bool   `json:"connected"`
		Account   string `json:"account,omitempty"`
		NoSpot    bool   `json:"no_spot"`
		Error     string `json:"error,omitempty"`
	} `json:"fediverse"`
}

func (s *Service) status() statusJSON {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out statusJSON
	out.Config = s.cfg
	b := &out.Bluesky
	b.Connected, b.Handle = s.bsky != nil, s.cfg.Bluesky.Handle
	b.NoSpot, b.Error, b.PostError, b.LastPost = s.tBsky.noSpot, s.tBsky.err, s.flashErr, s.state.LastPost
	b.Next, b.Latest = []scheduled{}, []scheduled{}
	now, loc := s.d.Now(), s.cfg.location()
	for _, p := range s.cfg.Bluesky.Periods {
		due := nextDue(p, now, loc, s.cfg.Bluesky.Hour)
		start, _ := lastPeriod(p, due, loc, s.cfg.Bluesky.Hour)
		b.Next = append(b.Next, scheduled{p, PeriodLabel(p, start), due})
		start, due = lastPeriod(p, now, loc, s.cfg.Bluesky.Hour)
		b.Latest = append(b.Latest, scheduled{p, PeriodLabel(p, start), due})
	}
	f := &out.Fediverse
	f.Connected, f.Account = s.fedi != nil, s.cfg.Fediverse.Account
	f.NoSpot, f.Error = s.tFedi.noSpot, s.tFedi.err
	return out
}

func (s *Service) getStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.status())
}

func (s *Service) putConfig(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	in := defaults()
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		fail(w, 400, "bad_request", "invalid JSON")
		return
	}
	if err := in.validate(); err != nil {
		fail(w, 400, "invalid_input", err.Error())
		return
	}
	s.mu.Lock()
	old := s.cfg
	// Accounts change only by connecting.
	in.Bluesky.Handle, in.Bluesky.PDS = old.Bluesky.Handle, old.Bluesky.PDS
	in.Fediverse.Instance, in.Fediverse.Account = old.Fediverse.Instance, old.Fediverse.Account
	in.Bluesky.EnabledAt = map[string]time.Time{}
	now := s.d.Now()
	for _, p := range in.Bluesky.Periods {
		// Switching posts back on doesn't catch up on what was skipped while off.
		if t, ok := old.Bluesky.EnabledAt[p]; ok && slices.Contains(old.Bluesky.Periods, p) && (old.Bluesky.Flashbacks || !in.Bluesky.Flashbacks) {
			in.Bluesky.EnabledAt[p] = t
		} else {
			in.Bluesky.EnabledAt[p] = now
		}
	}
	s.mu.Unlock()
	if err := s.kv.save(r.Context(), configKey, in); err != nil {
		fail(w, 500, "internal", "couldn't save")
		return
	}
	s.mu.Lock()
	s.cfg = in
	s.mu.Unlock()
	s.poke()
	writeJSON(w, 200, s.status())
}

func (s *Service) connectBluesky(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Handle      string `json:"handle"`
		AppPassword string `json:"app_password"`
		PDS         string `json:"pds"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil {
		fail(w, 400, "bad_request", "invalid JSON")
		return
	}
	in.Handle = strings.TrimPrefix(strings.TrimSpace(in.Handle), "@")
	in.AppPassword = strings.TrimSpace(in.AppPassword)
	in.PDS = strings.TrimRight(strings.TrimSpace(in.PDS), "/")
	if in.PDS != "" && !strings.Contains(in.PDS, "://") {
		in.PDS = "https://" + in.PDS
	}
	if in.Handle == "" || in.AppPassword == "" {
		fail(w, 400, "invalid_input", "handle and app password are needed")
		return
	}
	b := &Bluesky{HTTP: s.d.HTTP, Entry: in.PDS, Identifier: in.Handle, Password: in.AppPassword}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := b.Login(ctx); err != nil {
		if errors.Is(err, ErrAuth) {
			fail(w, 400, "auth_failed", "Bluesky refused that handle and app password.")
			return
		}
		fail(w, 502, "unreachable", err.Error())
		return
	}
	handle, _ := b.Account()
	if err := s.d.Secrets.Set(r.Context(), secretBlueskyPassword, in.AppPassword); err != nil {
		fail(w, 500, "internal", "couldn't save")
		return
	}
	s.mu.Lock()
	cfg := s.cfg
	cfg.Bluesky.Handle, cfg.Bluesky.PDS = handle, in.PDS
	s.mu.Unlock()
	if err := s.kv.save(r.Context(), configKey, cfg); err != nil {
		fail(w, 500, "internal", "couldn't save")
		return
	}
	s.mu.Lock()
	s.cfg, s.bsky = cfg, b
	s.tBsky = s.freshBluesky()
	s.mu.Unlock()
	s.poke()
	writeJSON(w, 200, s.status())
}

func (s *Service) connectFediverse(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Instance string `json:"instance"`
		Token    string `json:"token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&in); err != nil {
		fail(w, 400, "bad_request", "invalid JSON")
		return
	}
	inst, err := NormalizeInstance(in.Instance)
	in.Token = strings.TrimSpace(in.Token)
	if err != nil || in.Token == "" {
		fail(w, 400, "invalid_input", "server and access token are needed")
		return
	}
	m := &Mastodon{HTTP: s.d.HTTP, Instance: inst, Token: in.Token}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	a, err := m.Verify(ctx)
	if err != nil {
		if errors.Is(err, ErrToken) {
			fail(w, 400, "auth_failed", "The server refused that access token.")
			return
		}
		fail(w, 502, "unreachable", err.Error())
		return
	}
	if err := s.d.Secrets.Set(r.Context(), secretFediverseToken, in.Token); err != nil {
		fail(w, 500, "internal", "couldn't save")
		return
	}
	host := strings.TrimPrefix(strings.TrimPrefix(inst, "https://"), "http://")
	acct := a.Acct
	if !strings.Contains(acct, "@") {
		acct += "@" + host
	}
	s.mu.Lock()
	cfg := s.cfg
	cfg.Fediverse.Instance, cfg.Fediverse.Account = inst, "@"+acct
	s.mu.Unlock()
	if err := s.kv.save(r.Context(), configKey, cfg); err != nil {
		fail(w, 500, "internal", "couldn't save")
		return
	}
	s.mu.Lock()
	s.cfg, s.fedi = cfg, m
	s.tFedi = s.freshFediverse()
	s.mu.Unlock()
	s.poke()
	writeJSON(w, 200, s.status())
}

// disconnect takes the now-playing spot out of the profile (marks and
// all; nothing is left to see) and forgets the account.
func (s *Service) disconnectBluesky(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	b, cfg := s.bsky, s.cfg
	s.mu.Unlock()
	if b != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		if err := applyBluesky(ctx, b, cfg.Bluesky.Template, nil, true); err != nil {
			log.Printf("social: clearing the bio spot on disconnect: %v", err)
		}
		cancel()
	}
	if err := s.d.Secrets.Delete(r.Context(), secretBlueskyPassword); err != nil {
		fail(w, 500, "internal", "couldn't remove")
		return
	}
	cfg.Bluesky.Handle, cfg.Bluesky.PDS = "", ""
	_ = s.kv.save(r.Context(), configKey, cfg)
	s.mu.Lock()
	s.cfg, s.bsky, s.tBsky = cfg, nil, target{}
	s.mu.Unlock()
	writeJSON(w, 200, s.status())
}

func (s *Service) disconnectFediverse(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	m, cfg := s.fedi, s.cfg
	s.mu.Unlock()
	if m != nil {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		if err := applyFediverse(ctx, m, cfg.Fediverse.Template, nil, true); err != nil {
			log.Printf("social: clearing the profile spot on disconnect: %v", err)
		}
		cancel()
	}
	if err := s.d.Secrets.Delete(r.Context(), secretFediverseToken); err != nil {
		fail(w, 500, "internal", "couldn't remove")
		return
	}
	cfg.Fediverse.Instance, cfg.Fediverse.Account = "", ""
	_ = s.kv.save(r.Context(), configKey, cfg)
	s.mu.Lock()
	s.cfg, s.fedi, s.tFedi = cfg, nil, target{}
	s.mu.Unlock()
	writeJSON(w, 200, s.status())
}

// preview draws image i of the post for the newest finished period, with
// the image settings being edited:
// image=grid|cards, kind, size, captions, cards=a,b, bg, bg2, fg, accent.
func (s *Service) preview(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	p := q.Get("period")
	if !slices.Contains(Periods, p) {
		fail(w, 400, "invalid_input", "period is week, month or year")
		return
	}
	cfg, err := s.previewConfig(q)
	if err != nil {
		fail(w, 400, "invalid_input", err.Error())
		return
	}
	i, _ := strconv.Atoi(q.Get("i"))
	img, err := s.Render(r.Context(), p, cfg, i)
	if errors.Is(err, errNoPicture) {
		fail(w, 404, "empty", "nothing to draw for that period")
		return
	}
	if err != nil {
		log.Printf("social: preview: %v", err)
		fail(w, 500, "internal", "couldn't draw the image")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_ = png.Encode(w, img)
}

func (s *Service) postNow(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Period string `json:"period"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil || !slices.Contains(Periods, in.Period) {
		fail(w, 400, "invalid_input", "period is week, month or year")
		return
	}
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	start, _ := lastPeriod(in.Period, s.d.Now(), cfg.location(), cfg.Bluesky.Hour)
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	rec, err := s.postFlashback(ctx, in.Period, start)
	if errors.Is(err, errNoListens) {
		fail(w, 400, "empty", "No listens in "+PeriodLabel(in.Period, start)+".")
		return
	}
	if err != nil {
		fail(w, 502, "post_failed", err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"post": rec, "status": s.status()})
}

// previewConfig is the saved config with the settings being edited, from
// the query, laid over it.
func (s *Service) previewConfig(q url.Values) (Config, error) {
	s.mu.Lock()
	cfg := s.cfg
	s.mu.Unlock()
	b := &cfg.Bluesky
	if v := q.Get("image"); v != "" {
		b.Image = v
	}
	if v := q.Get("kind"); v != "" {
		b.Grid.Kind = v
	}
	if v, err := strconv.Atoi(q.Get("size")); err == nil {
		b.Grid.Size = v
	}
	if v := q.Get("captions"); v != "" {
		b.Grid.Captions = v
	}
	if q.Has("cards") {
		b.Cards = strings.Split(q.Get("cards"), ",")
	}
	if bg := q.Get("bg"); bg != "" {
		cfg.Palette = card.Palette{BG: bg, BG2: q.Get("bg2"), FG: q.Get("fg"), Accent: q.Get("accent")}
	}
	if q.Has("site") {
		cfg.Site = q.Get("site")
	}
	if v, err := strconv.ParseBool(q.Get("show_url")); err == nil {
		cfg.ShowURL = v
	}
	if q.Has("text") {
		cfg.Bluesky.Text = q.Get("text")
	}
	err := cfg.validate()
	return cfg, err
}

// previewPost is the post a flashback would make, with the settings being
// edited: the first of periods (comma-separated) with something to show.
func (s *Service) previewPost(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	cfg, err := s.previewConfig(q)
	if err != nil {
		fail(w, 400, "invalid_input", err.Error())
		return
	}
	var order []string
	for _, p := range strings.Split(q.Get("periods"), ",") {
		if slices.Contains(Periods, p) && !slices.Contains(order, p) {
			order = append(order, p)
		}
	}
	type post struct {
		Period string `json:"period"`
		Label  string `json:"label"`
		Text   string `json:"text"`
		Link   string `json:"link,omitempty"`
		Alt    string `json:"alt"`
		Width  int    `json:"width"`
		Height int    `json:"height"`
		Handle string `json:"handle"`
		Name   string `json:"name,omitempty"`
		Avatar string `json:"avatar,omitempty"`
	}
	var out *post
	for _, p := range order {
		start, _ := lastPeriod(p, s.d.Now(), cfg.location(), cfg.Bluesky.Hour)
		rc, err := s.recap(r.Context(), p, start)
		if err != nil {
			log.Printf("social: preview post: %v", err)
			fail(w, 500, "internal", "couldn't load the flashback")
			return
		}
		label := PeriodLabel(p, start)
		alt, wd, ht, ok := pictureInfo(cfg, rc, label)
		if !ok {
			continue
		}
		link := recapLink(cfg.Site, p, start)
		out = &post{Period: p, Label: label, Text: postText(cfg.Bluesky.Text, rc, label, link), Link: link, Alt: alt, Width: wd, Height: ht}
		break
	}
	if out == nil {
		fail(w, 404, "empty", "nothing to show yet")
		return
	}
	s.mu.Lock()
	bsky := s.bsky
	out.Handle = cfg.Bluesky.Handle
	s.mu.Unlock()
	if bsky != nil {
		c, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		if p, err := bsky.GetProfile(c); err == nil {
			out.Name, _ = p.Value["displayName"].(string)
			out.Avatar = avatarURL(bsky, p)
		}
		cancel()
	}
	writeJSON(w, 200, out)
}

// avatarURL is the profile picture on Bluesky's image service, "" for none.
func avatarURL(b *Bluesky, p Profile) string {
	a, _ := p.Value["avatar"].(map[string]any)
	ref, _ := a["ref"].(map[string]any)
	cid, _ := ref["$link"].(string)
	_, did := b.Account()
	if cid == "" || did == "" {
		return ""
	}
	return "https://cdn.bsky.app/img/avatar/plain/" + did + "/" + cid + "@jpeg"
}
