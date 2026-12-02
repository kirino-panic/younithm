// Package social connects the owner's Bluesky and Fediverse accounts:
// flashbacks posted to Bluesky on a schedule, and now-playing kept in the
// Bluesky bio and a Fediverse profile field.
package social

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"younithm/internal/social/card"
)

// Config is what the owner sets. Account fields (handle, server) change
// only through connecting and disconnecting.
type Config struct {
	Site      string          `json:"site"`     // "music.example.com", where {link} points; "" for no link
	ShowURL   bool            `json:"show_url"` // whether images show Site
	TZ        string          `json:"tz"`       // when periods start and end
	Style     string          `json:"style"`
	Palette   card.Palette    `json:"palette"` // the card colours, resolved by the browser from Style
	Bluesky   BlueskyConfig   `json:"bluesky"`
	Fediverse FediverseConfig `json:"fediverse"`
}

type BlueskyConfig struct {
	Handle     string    `json:"handle"` // set on connect
	PDS        string    `json:"pds"`    // sign-in server, "" for bsky.social
	NowPlaying bool      `json:"now_playing"`
	Template   string    `json:"template"` // the text put in the bio's {younithm} spot
	Idle       Idle      `json:"idle"`
	Flashbacks bool      `json:"flashbacks"` // whether flashbacks post at all
	Periods    []string  `json:"periods"`    // flashbacks to post: week, month, year
	Image      string    `json:"image"`      // "grid" or "cards"
	Grid       card.Grid `json:"grid"`
	Cards      []string  `json:"cards"` // card variants attached, at most 4
	Text       string    `json:"text"`  // the post's text
	Hour       int       `json:"hour"`  // local hour a period's post goes out, the day after it ends
	// When each period was switched on; periods due before that aren't posted.
	EnabledAt map[string]time.Time `json:"enabled_at,omitempty"`
}

type FediverseConfig struct {
	Instance   string `json:"instance"` // set on connect
	Account    string `json:"account"`  // set on connect
	NowPlaying bool   `json:"now_playing"`
	Template   string `json:"template"` // the text put in the {younithm} spot (bio or a field)
	Idle       Idle   `json:"idle"`
}

// Idle is what the spot shows while nothing plays: nothing, or Template
// filled in with the last track played.
type Idle struct {
	Custom   bool   `json:"custom"`
	Template string `json:"template"`
}

const (
	DefaultBioTemplate   = "🎧 {artist} – {title}"
	DefaultFieldTemplate = "🎧 {artist} – {title}"
	DefaultIdleTemplate  = "Last played: {artist} – {title}"
	DefaultPostText      = "My flashback for {period} 🎧\n{link}"
	DefaultHour          = 9

	secretBlueskyPassword = "social.bluesky.app_password"
	secretFediverseToken  = "social.fediverse.token"

	configKey = "social.config"
	stateKey  = "social.state"

	maxTemplate = 200
)

// Periods that can post, in order.
var Periods = []string{"week", "month", "year"}

func defaults() Config {
	return Config{
		Style: "dark", ShowURL: true,
		Bluesky: BlueskyConfig{
			Template: DefaultBioTemplate, Text: DefaultPostText, Hour: DefaultHour,
			Image: "grid", Grid: card.DefaultGrid, Cards: []string{string(card.Overview)}, Periods: []string{"month"},
			Idle: Idle{Template: DefaultIdleTemplate},
		},
		Fediverse: FediverseConfig{Template: DefaultFieldTemplate, Idle: Idle{Template: DefaultIdleTemplate}},
	}
}

// State is what the service remembers having done.
type State struct {
	Posted   map[string]string `json:"posted"` // period -> start date of the last one posted (or skipped)
	LastPost *PostRecord       `json:"last_post,omitempty"`
}

// PostRecord is a flashback posted.
type PostRecord struct {
	Period string    `json:"period"`
	Label  string    `json:"label"`
	URL    string    `json:"url"`
	At     time.Time `json:"at"`
}

type kv struct{ read, write *sql.DB }

func (s kv) load(ctx context.Context, key string, v any) error {
	var raw string
	err := s.read.QueryRowContext(ctx, `SELECT value FROM admin_setting WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(raw), v)
}

func (s kv) save(ctx context.Context, key string, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.write.ExecContext(ctx, `INSERT INTO admin_setting (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value,
		updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')`, key, string(raw))
	return err
}

// validate checks c and tidies it in place.
func (c *Config) validate() error {
	c.Site = strings.TrimSpace(c.Site)
	c.Site = strings.TrimPrefix(strings.TrimPrefix(c.Site, "https://"), "http://")
	c.Site = strings.TrimRight(c.Site, "/")
	if len(c.Site) > 200 || strings.ContainsAny(c.Site, " \t\n?#") {
		return errors.New("site address isn't valid")
	}
	if c.TZ != "" {
		if _, err := time.LoadLocation(c.TZ); err != nil {
			return fmt.Errorf("unknown time zone %q", c.TZ)
		}
	}
	if c.Style != "theme" && c.Style != "dark" && c.Style != "light" {
		c.Style = "dark"
	}
	for _, h := range []string{c.Palette.BG, c.Palette.BG2, c.Palette.FG, c.Palette.Accent} {
		if h != "" && !card.ValidHex(h) {
			return errors.New("palette colours must be #rrggbb")
		}
	}
	b := &c.Bluesky
	b.PDS = strings.TrimSpace(b.PDS)
	for _, t := range []string{b.Template, b.Text, c.Fediverse.Template, b.Idle.Template, c.Fediverse.Idle.Template} {
		if utf8.RuneCountInString(t) > maxTemplate {
			return fmt.Errorf("templates can be up to %d characters", maxTemplate)
		}
	}
	if strings.TrimSpace(b.Template) == "" {
		b.Template = DefaultBioTemplate
	}
	if strings.TrimSpace(c.Fediverse.Template) == "" {
		c.Fediverse.Template = DefaultFieldTemplate
	}
	for _, i := range []*Idle{&b.Idle, &c.Fediverse.Idle} {
		if strings.TrimSpace(i.Template) == "" {
			i.Template = DefaultIdleTemplate
		}
	}
	if b.Image != "cards" {
		b.Image = "grid"
	}
	if b.Grid == (card.Grid{}) {
		b.Grid = card.DefaultGrid
	}
	if !b.Grid.Valid() {
		return errors.New("grid isn't valid")
	}
	if b.Hour < 0 || b.Hour > 23 {
		return errors.New("hour must be 0 to 23")
	}
	var ps []string
	for _, p := range Periods {
		if slices.Contains(b.Periods, p) {
			ps = append(ps, p)
		}
	}
	if len(ps) != len(dedupe(b.Periods)) {
		return errors.New("periods are week, month and year")
	}
	// One period posts at a time.
	if len(ps) > 1 {
		ps = ps[:1]
	}
	if len(ps) == 0 {
		ps = []string{"month"}
	}
	b.Periods = ps
	var cs []string
	for _, v := range card.AllVariants {
		if slices.Contains(b.Cards, string(v)) {
			cs = append(cs, string(v))
		}
	}
	if len(cs) != len(dedupe(b.Cards)) {
		return errors.New("unknown card")
	}
	// One card per post, like the grid.
	if len(cs) > 1 {
		cs = cs[:1]
	}
	if len(cs) == 0 {
		cs = []string{string(card.Overview)}
	}
	b.Cards = cs
	return nil
}

func dedupe(xs []string) []string {
	var out []string
	for _, x := range xs {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

// location is c's time zone, UTC when unset.
func (c Config) location() *time.Location {
	if c.TZ != "" {
		if l, err := time.LoadLocation(c.TZ); err == nil {
			return l
		}
	}
	return time.UTC
}

func (c Config) palette() card.Palette {
	if c.Palette.BG == "" {
		return card.DefaultPalette
	}
	return c.Palette
}
