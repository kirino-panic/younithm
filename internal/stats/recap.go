package stats

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"time"

	"younithm/internal/names"
)

// A recap covers a calendar period in the viewer's time zone and compares it
// with the period before.

const dateFormat = "2006-01-02"

// recapPeriods are the named periods. "week", "month" and "year" take at, any
// date inside the one wanted; "custom" takes from and to as dates.
var recapPeriods = map[string]bool{
	"week": true, "month": true, "year": true,
	"last_week": true, "last_month": true, "last_year": true, "this_year": true, "all_time": true, "custom": true,
}

var errPeriod = errors.New("period must be week, month, year, last_week, last_month, last_year, this_year, all_time or custom")
var errCustom = errors.New("custom needs from and to as YYYY-MM-DD, from not after to")
var errAt = errors.New("week, month and year need at as YYYY-MM-DD, not after today")

// period is a resolved recap period. Dates are local and inclusive; the
// windows are the same days as UTC bounds.
type period struct {
	from, to         time.Time // local midnights: first day, day after the last
	prevFrom, prevTo time.Time
	noPrev           bool // all time: nothing before it to compare with
}

func midnight(y int, m time.Month, d int, loc *time.Location) time.Time {
	return time.Date(y, m, d, 0, 0, 0, 0, loc)
}

// resolvePeriod works out the days a recap covers. Weeks start on Monday.
// A week, month or year that hasn't ended yet, like "this year", runs to the
// end of today and is compared with the one before up to the same point.
// "All time" runs from the day of first, the first listen (now when there is
// none), to the end of today, and has no previous period. For week, month and
// year, from carries the at date.
func resolvePeriod(name, from, to string, now, first time.Time, loc *time.Location) (period, error) {
	n := now.In(loc)
	today := midnight(n.Year(), n.Month(), n.Day(), loc)
	var p period
	switch name {
	case "week", "month", "year":
		at, err := time.ParseInLocation(dateFormat, from, loc)
		if err != nil || at.After(today) {
			return p, errAt
		}
		y, m, d := 0, 0, 0 // one step of the unit
		switch name {
		case "week":
			at = midnight(at.Year(), at.Month(), at.Day(), loc)
			p.from, d = at.AddDate(0, 0, -((int(at.Weekday())+6)%7)), 7
		case "month":
			p.from, m = midnight(at.Year(), at.Month(), 1, loc), 1
		case "year":
			p.from, y = midnight(at.Year(), 1, 1, loc), 1
		}
		p.to = p.from.AddDate(y, m, d)
		p.prevFrom, p.prevTo = p.from.AddDate(-y, -m, -d), p.from
		if end := today.AddDate(0, 0, 1); p.to.After(end) {
			p.to, p.prevTo = end, end.AddDate(-y, -m, -d)
		}
	case "last_week":
		mon := today.AddDate(0, 0, -((int(today.Weekday()) + 6) % 7))
		p.from, p.to = mon.AddDate(0, 0, -7), mon
		p.prevFrom, p.prevTo = mon.AddDate(0, 0, -14), p.from
	case "last_month":
		first := midnight(n.Year(), n.Month(), 1, loc)
		p.from, p.to = first.AddDate(0, -1, 0), first
		p.prevFrom, p.prevTo = first.AddDate(0, -2, 0), p.from
	case "last_year":
		jan := midnight(n.Year(), 1, 1, loc)
		p.from, p.to = jan.AddDate(-1, 0, 0), jan
		p.prevFrom, p.prevTo = jan.AddDate(-2, 0, 0), p.from
	case "this_year":
		jan := midnight(n.Year(), 1, 1, loc)
		p.from, p.to = jan, today.AddDate(0, 0, 1)
		p.prevFrom, p.prevTo = jan.AddDate(-1, 0, 0), p.to.AddDate(-1, 0, 0)
	case "all_time":
		f := first.In(loc)
		p.from, p.to = midnight(f.Year(), f.Month(), f.Day(), loc), today.AddDate(0, 0, 1)
		if p.from.After(today) {
			p.from = today
		}
		p.noPrev = true
	case "custom":
		f, err1 := time.ParseInLocation(dateFormat, from, loc)
		t, err2 := time.ParseInLocation(dateFormat, to, loc)
		if err1 != nil || err2 != nil || t.Before(f) {
			return p, errCustom
		}
		f = midnight(f.Year(), f.Month(), f.Day(), loc)
		end := midnight(t.Year(), t.Month(), t.Day()+1, loc)
		days := 0
		for d := f; d.Before(end); d = d.AddDate(0, 0, 1) {
			days++
		}
		p.from, p.to = f, end
		p.prevFrom, p.prevTo = f.AddDate(0, 0, -days), f
	default:
		return p, errPeriod
	}
	return p, nil
}

func bound(t time.Time) string { return t.UTC().Format(timeFormat) }

func (p period) cur() window  { return window{bound(p.from), bound(p.to)} }
func (p period) prev() window { return window{bound(p.prevFrom), bound(p.prevTo)} }

// dates are the first and last local day of [from, to).
func dates(from, to time.Time) dateRange {
	return dateRange{from.Format(dateFormat), to.AddDate(0, 0, -1).Format(dateFormat)}
}

type dateRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type discoveries struct {
	Artists    int64     `json:"artists"`
	Tracks     int64     `json:"tracks"`
	TopArtists []topItem `json:"top_artists"`
	TopTracks  []topItem `json:"top_tracks"`
}

type streak struct {
	Days int64  `json:"days"`
	From string `json:"from"`
	To   string `json:"to"`
}

type recap struct {
	Period         string     `json:"period"`
	TZ             string     `json:"tz"`
	First          string     `json:"first"` // the day of the first listen (today when there is none)
	From           string     `json:"from"`
	To             string     `json:"to"`
	Previous       *dateRange `json:"previous"` // null for all time
	Totals         totals     `json:"totals"`
	PreviousTotals *totals    `json:"previous_totals"` // null for all time
	Top            struct {
		Artists []topItem `json:"artists"`
		Tracks  []topItem `json:"tracks"`
		Albums  []topItem `json:"albums"`
	} `json:"top"`
	Discoveries   discoveries `json:"discoveries"`
	PerDay        []day       `json:"per_day"`
	PerHour       [24]int64   `json:"per_hour"`
	BusiestDay    *day        `json:"busiest_day"`
	LongestStreak *streak     `json:"longest_streak"`
}

// How many entries the top lists and the discovery lists hold. The page and
// cards show the first ten and the largest share grid 25; the rest move up
// when entries are left out of an image.
const (
	recapTop      = 50
	recapDiscover = 5
)

func (h *Handler) recap(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	name := q.Get("period")
	loc := zone(q.Get("tz"))
	ctx := r.Context()
	first := h.now()
	var f sql.NullString
	if err := h.read.QueryRowContext(ctx, `SELECT MIN(played_at) FROM scrobble WHERE user_id = 1`).Scan(&f); err != nil {
		log.Printf("stats: recap: %v", err)
		apiError(w, 500, "internal error")
		return
	}
	if t, err := time.Parse(time.RFC3339Nano, f.String); f.Valid && err == nil {
		first = t
	}
	from := q.Get("from")
	if name == "week" || name == "month" || name == "year" {
		from = q.Get("at")
	}
	p, err := resolvePeriod(name, from, q.Get("to"), h.now(), first, loc)
	if err != nil {
		apiError(w, 400, err.Error())
		return
	}
	key := name + "|" + loc.String() + "|" + bound(p.from) + "|" + bound(p.to)
	out, err := h.recaps.get(ctx, h, key, func() (*recap, error) { return h.buildRecap(ctx, name, p, loc) })
	if err == nil {
		// The day of the first listen, for pickers; the cached recap is shared, so copy.
		c := *out
		c.First = first.In(loc).Format(dateFormat)
		out = &c
	}
	if err != nil {
		log.Printf("stats: recap: %v", err)
		apiError(w, 500, "internal error")
		return
	}
	writeJSON(w, 200, out)
}

func (h *Handler) buildRecap(ctx context.Context, name string, p period, loc *time.Location) (*recap, error) {
	cur := p.cur()
	cd := dates(p.from, p.to)
	out := &recap{Period: name, TZ: loc.String(), From: cd.From, To: cd.To}
	var err error
	if out.Totals, err = h.totals(ctx, cur); err != nil {
		return nil, err
	}
	if !p.noPrev {
		prev := dates(p.prevFrom, p.prevTo)
		pt, err := h.totals(ctx, p.prev())
		if err != nil {
			return nil, err
		}
		out.Previous, out.PreviousTotals = &prev, &pt
	}
	for kind, dst := range map[string]*[]topItem{
		"artists": &out.Top.Artists, "tracks": &out.Top.Tracks, "albums": &out.Top.Albums,
	} {
		if *dst, err = h.topItems(ctx, kind, cur, recapTop); err != nil {
			return nil, err
		}
	}
	if out.Discoveries, err = h.discoveries(ctx, cur); err != nil {
		return nil, err
	}
	if out.PerDay, out.PerHour, err = h.buckets(ctx, cur, loc); err != nil {
		return nil, err
	}
	out.BusiestDay, out.LongestStreak = busiest(out.PerDay), longestStreak(out.PerDay)
	return out, nil
}

// Discoveries are matched artists and tracks first heard in w: their first
// play ever falls inside it, so every play counted is inside w too. Unmatched
// listens are left out, since a raw string may be an artist already heard
// under another spelling.
const discoveredArtists = `
SELECT a.name, a.id, NULL, COUNT(*) AS plays
FROM scrobble s
JOIN recording_artist ra ON ra.recording_id = s.recording_id AND ra.role = 'primary'
JOIN artist a ON a.id = ra.artist_id
WHERE s.user_id = 1 AND s.played_at < ?2
GROUP BY a.id HAVING MIN(s.played_at) >= ?1
ORDER BY plays DESC, a.name`

var discoveredTracks = `
SELECT rec.title, rec.id, ` + names.LineSQL(names.Recording, "rec.id") + `, COUNT(*) AS plays
FROM scrobble s JOIN recording rec ON rec.id = s.recording_id
WHERE s.user_id = 1 AND s.played_at < ?2
GROUP BY rec.id HAVING MIN(s.played_at) >= ?1
ORDER BY plays DESC, rec.title`

func (h *Handler) discoveries(ctx context.Context, w window) (discoveries, error) {
	d := discoveries{}
	var err error
	if d.Artists, d.TopArtists, err = h.discovered(ctx, "artists", discoveredArtists, w); err != nil {
		return d, err
	}
	d.Tracks, d.TopTracks, err = h.discovered(ctx, "tracks", discoveredTracks, w)
	return d, err
}

// discovered runs a discovery query: how many rows, and the first few.
func (h *Handler) discovered(ctx context.Context, kind, q string, w window) (int64, []topItem, error) {
	rows, err := h.read.QueryContext(ctx, q, w.from, w.to)
	if err != nil {
		return 0, nil, err
	}
	defer rows.Close()
	var n int64
	items := []topItem{}
	for rows.Next() {
		n++
		if len(items) == recapDiscover {
			continue
		}
		var it topItem
		var artist sql.NullString
		if err := rows.Scan(&it.Name, &it.ID, &artist, &it.Plays); err != nil {
			return 0, nil, err
		}
		if artist.Valid && artist.String != "" {
			it.Artist = &artist.String
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return 0, nil, err
	}
	rows.Close()
	h.decorate(ctx, kind, items)
	return n, items, nil
}

// busiest is the day with the most plays (the earliest on a tie).
func busiest(days []day) *day {
	var best *day
	for i := range days {
		if best == nil || days[i].Plays > best.Plays {
			d := days[i]
			best = &d
		}
	}
	return best
}

// longestStreak is the longest run of consecutive days with plays (the
// earliest on a tie).
func longestStreak(days []day) *streak {
	var best, run *streak
	var prev time.Time
	for _, d := range days {
		t, err := time.Parse(dateFormat, d.Date)
		if err != nil {
			continue
		}
		if run != nil && t.Equal(prev.AddDate(0, 0, 1)) {
			run.Days++
			run.To = d.Date
		} else {
			run = &streak{1, d.Date, d.Date}
		}
		if best == nil || run.Days > best.Days {
			s := *run
			best = &s
		}
		prev = t
	}
	return best
}

// recapCache keeps built recaps until a listen arrives or recapTTL passes, so
// an edit (a merge, a changed name) can take that long to show.
type recapCache struct {
	mu      sync.Mutex
	last    int64 // newest listen id when filled
	entries map[string]recapEntry
}

type recapEntry struct {
	at  time.Time
	val *recap
}

const (
	recapTTL     = 5 * time.Minute
	recapEntries = 64
)

func (c *recapCache) get(ctx context.Context, h *Handler, key string, build func() (*recap, error)) (*recap, error) {
	var last int64
	if err := h.read.QueryRowContext(ctx, `SELECT COALESCE(MAX(id), 0) FROM scrobble`).Scan(&last); err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.entries == nil || last != c.last || len(c.entries) >= recapEntries {
		c.entries, c.last = map[string]recapEntry{}, last
	}
	if e, ok := c.entries[key]; ok && h.now().Sub(e.at) <= recapTTL {
		c.mu.Unlock()
		return e.val, nil
	}
	c.mu.Unlock()
	v, err := build()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.last == last {
		c.entries[key] = recapEntry{h.now(), v}
	}
	c.mu.Unlock()
	return v, nil
}

// Recap returns the recap JSON GET /stats/recap gives for period ("week",
// "month" or "year") around at, in loc, without the visibility gate. Social
// posts draw their cards from it.
func (h *Handler) Recap(ctx context.Context, period, at string, loc *time.Location) ([]byte, error) {
	q := url.Values{"period": {period}, "at": {at}, "tz": {loc.String()}}
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/recap?"+q.Encode(), nil)
	rec := httptest.NewRecorder()
	h.recap(rec, req)
	if rec.Code != http.StatusOK {
		return nil, fmt.Errorf("stats: recap: HTTP %d: %s", rec.Code, strings.TrimSpace(rec.Body.String()))
	}
	return rec.Body.Bytes(), nil
}

// PrimaryArtist is the first artist credited on a library track, by the
// name shown for it; "" when it has no credits.
func (h *Handler) PrimaryArtist(ctx context.Context, recordingID int64) (string, error) {
	cs, err := h.credits(ctx, recordingCredits, recordingID)
	if err != nil || len(cs) == 0 {
		return "", err
	}
	if cs[0].CreditedName != "" {
		return cs[0].CreditedName, nil
	}
	return h.disp(ctx, names.Artist, cs[0].ID, cs[0].Name), nil
}

// LastPlayed is the newest scrobble as the Recent list shows it (preferred
// names applied), and its primary artist ("" when unmatched); ok is false
// when there is none.
func (h *Handler) LastPlayed(ctx context.Context) (artist, primary, title, album string, ok bool, err error) {
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/recent?limit=1", nil)
	rec := httptest.NewRecorder()
	h.recent(rec, req)
	if rec.Code != http.StatusOK {
		return "", "", "", "", false, fmt.Errorf("stats: recent: HTTP %d: %s", rec.Code, strings.TrimSpace(rec.Body.String()))
	}
	var out struct {
		Items []recentItem `json:"items"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		return "", "", "", "", false, err
	}
	if len(out.Items) == 0 {
		return "", "", "", "", false, nil
	}
	it := out.Items[0]
	if it.Album != nil {
		album = *it.Album
	}
	if len(it.Artists) > 0 {
		primary = it.Artists[0].Name
		if it.Artists[0].CreditedName != "" {
			primary = it.Artists[0].CreditedName
		}
	}
	return it.Artist, primary, it.Title, album, true, nil
}
