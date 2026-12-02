package social

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"
)

// Bluesky bios hold 256 characters. Runes count at least as many as
// Bluesky's graphemes, so staying under in runes stays under there.
const (
	bioMax   = 256
	fieldMax = 255
)

// fill puts a track into a template.
// Song is a track as profile text names it.
type Song struct {
	Artist  string // the primary artist; the whole credit when the track isn't matched
	Artists string // every artist, as credited
	Title   string
	Album   string
}

func fill(tmpl string, t Song) string {
	return strings.TrimSpace(strings.NewReplacer("{artists}", t.Artists, "{artist}", t.Artist, "{title}", t.Title, "{album}", t.Album).Replace(tmpl))
}

// fitLine fills tmpl, cutting the track's names (title first) until the
// result has at most max runes. "" if even the bare template is too long.
func fitLine(tmpl string, t Song, max int) string {
	s := fill(tmpl, t)
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	cut := func(v string, n int) string {
		r := []rune(v)
		if n <= 0 {
			return "…"
		}
		if len(r) <= n {
			return v
		}
		return strings.TrimRight(string(r[:n]), " ") + "…"
	}
	over := utf8.RuneCountInString(s) - max
	for _, f := range []struct {
		v  *string
		ph string
	}{{&t.Title, "{title}"}, {&t.Artists, "{artists}"}, {&t.Artist, "{artist}"}, {&t.Album, "{album}"}} {
		n := utf8.RuneCountInString(*f.v)
		if over <= 0 || n <= 1 || !strings.Contains(tmpl, f.ph) {
			continue
		}
		*f.v = cut(*f.v, max0(n-over-1))
		s = fill(tmpl, t)
		over = utf8.RuneCountInString(s) - max
	}
	if utf8.RuneCountInString(s) > max {
		return ""
	}
	return s
}

func max0(n int) int {
	if n < 0 {
		return 0
	}
	return n
}

// Token marks where now-playing goes: the owner types it into their bio
// (or, on the Fediverse, a profile field's value) on the network itself.
// Younithm puts the text there between two invisible marks, so it finds
// the spot again after the token is gone and while nothing plays, and the
// rest of the bio stays the owner's to edit.
const Token = "{younithm}"

// mark is U+2063 INVISIBLE SEPARATOR: no width, and nobody types it.
const mark = "\u2063"

// A spot alone on its line takes one line break with it while it's empty.
// One of these between the marks says which side to put it back on.
const (
	brokeBefore = "\u2064" // INVISIBLE PLUS
	brokeAfter  = "\u2062" // INVISIBLE TIMES
)

// errNoSpot means neither the token nor a marked spot is there.
var errNoSpot = errors.New("no {younithm} spot")

// spot splits s around the now-playing spot: the token when there is one
// (an older marked spot is then dropped, so there is only ever one), else
// the marked section. A line break given up while empty is back in before
// or after.
func spot(s string) (before, after string, ok bool) {
	if strings.Contains(s, Token) {
		before, after, _ = strings.Cut(dropMarked(s), Token)
		return before, after, true
	}
	before, rest, ok := strings.Cut(s, mark)
	if !ok {
		return "", "", false
	}
	inside, after, paired := strings.Cut(rest, mark)
	if !paired {
		return before, rest, true // one mark left: the spot is there
	}
	// Nothing to separate the spot from if the owner has since cut that side.
	switch {
	case inside == brokeBefore && before != "":
		before += "\n"
	case inside == brokeAfter && after != "":
		after = "\n" + after
	}
	return before, after, true
}

// dropMarked removes a marked section (or a stray mark) from s, along with
// its line if nothing else is on it.
func dropMarked(s string) string {
	before, rest, ok := strings.Cut(s, mark)
	if !ok {
		return s
	}
	inside, after, paired := strings.Cut(rest, mark)
	if !paired || strings.Contains(inside, Token) { // keep a token typed inside
		return before + strings.Replace(rest, mark, "", 1)
	}
	before, after, _ = collapse(before, after)
	return before + after
}

// breakAt is the length of the line break s starts with, 0 if none.
func breakAt(s string) int {
	switch {
	case strings.HasPrefix(s, "\n"):
		return 1
	case strings.HasPrefix(s, "\r\n"):
		return 2
	}
	return 0
}

// collapse takes one line break from around a spot that has its line to
// itself. broke says which, "" if neither.
func collapse(before, after string) (b, a, broke string) {
	alone := (before == "" || strings.HasSuffix(before, "\n")) && (after == "" || breakAt(after) > 0)
	switch {
	case alone && before != "":
		return strings.TrimSuffix(strings.TrimSuffix(before, "\n"), "\r"), after, brokeBefore
	case alone && after != "":
		return before, after[breakAt(after):], brokeAfter
	}
	return before, after, ""
}

// place puts text in s's spot, cutting the track's names to keep s within
// max runes. With nothing to show, a spot alone on its line gives up the
// line. remove takes the spot out altogether, marks too.
func place(s, tmpl string, t *Song, max int, remove bool) (string, error) {
	before, after, ok := spot(s)
	if !ok {
		if remove {
			return s, nil
		}
		return s, errNoSpot
	}
	if remove {
		before, after, _ = collapse(before, after)
		return before + after, nil
	}
	text := ""
	if t == nil {
		before, after, text = collapse(before, after)
	} else {
		room := max - utf8.RuneCountInString(before) - utf8.RuneCountInString(after) - 2
		if text = fitLine(tmpl, *t, room); text == "" {
			return s, errTooLong
		}
	}
	return before + mark + text + mark + after, nil
}

var errTooLong = errors.New("the bio is too long to fit what's playing")

// applyBluesky puts the text for t (nothing when t is nil) in the bio's
// spot; remove takes the spot out.
func applyBluesky(ctx context.Context, b *Bluesky, tmpl string, t *Song, remove bool) error {
	for try := 0; ; try++ {
		p, err := b.GetProfile(ctx)
		if err != nil {
			return err
		}
		next, err := place(p.Description(), tmpl, t, bioMax, remove)
		if err != nil {
			return err
		}
		if next == p.Description() {
			return nil
		}
		if next == "" {
			delete(p.Value, "description")
		} else {
			p.Value["description"] = next
		}
		err = b.PutProfile(ctx, p)
		if errors.Is(err, ErrConflict) && try == 0 {
			continue
		}
		return err
	}
}

// Mastodon's default limits; other servers allow at least as much.
const noteMax = 500

// applyFediverse puts the text for t in the spot, looking in the bio first
// and then each field's value; remove takes the spot out.
func applyFediverse(ctx context.Context, m *Mastodon, tmpl string, t *Song, remove bool) error {
	a, err := m.Verify(ctx)
	if err != nil {
		return err
	}
	if _, _, ok := spot(a.Note); ok {
		next, err := place(a.Note, tmpl, t, noteMax, remove)
		if err != nil || next == a.Note {
			return err
		}
		return m.SetNote(ctx, next)
	}
	for i, f := range a.Fields {
		if _, _, ok := spot(f.Value); !ok {
			continue
		}
		next, err := place(f.Value, tmpl, t, fieldMax, remove)
		if err != nil || next == f.Value {
			return err
		}
		fields := append([]Field(nil), a.Fields...)
		fields[i].Value = next
		return m.SetFields(ctx, fields, len(a.Fields))
	}
	if remove {
		return nil
	}
	return errNoSpot
}

// target is one profile kept in step with now-playing.
type target struct {
	want      string // the text wanted there ("" for none)
	idle      bool   // want is what shows while nothing plays
	wantSince time.Time
	applied   string // the text last put there; unknown is a value nothing matches
	lastWrite time.Time
	retryAt   time.Time
	backoff   time.Duration
	err       string
	errAt     time.Time
	noSpot    bool // the profile has no {younithm} spot yet
}

const unknown = "\x00unknown"

// How long a change must hold before it is written (skipping through
// tracks writes once), how long nothing must play before the line goes
// (a pause doesn't remove it), and the least time between writes. Fediverse
// writes go to every follower's server, so they wait longer.
const (
	settle       = 8 * time.Second
	settleRemove = 2 * time.Minute
	gapBluesky   = 20 * time.Second
	gapFediverse = 60 * time.Second
)

// due reports whether t should be written now, and if not, when to look
// again (zero for never).
func (t *target) due(now time.Time, gap time.Duration) (bool, time.Time) {
	if t.want == t.applied {
		return false, time.Time{}
	}
	hold := settle
	if t.want == "" || t.idle {
		hold = settleRemove
	}
	at := t.wantSince.Add(hold)
	if w := t.lastWrite.Add(gap); w.After(at) {
		at = w
	}
	if t.retryAt.After(at) {
		at = t.retryAt
	}
	if now.Before(at) {
		return false, at
	}
	return true, time.Time{}
}

func (t *target) setWant(s string, idle bool, now time.Time) {
	if s != t.want {
		t.want, t.idle, t.wantSince = s, idle, now
	}
}

func (t *target) failed(now time.Time, err error) {
	t.noSpot = errors.Is(err, errNoSpot)
	if t.noSpot {
		// Waiting for the owner to add the token: look again each minute.
		t.backoff, t.retryAt, t.err, t.errAt = 0, now.Add(time.Minute), "", now
		return
	}
	if t.backoff == 0 {
		t.backoff = time.Minute
	} else {
		t.backoff = min(t.backoff*2, 30*time.Minute)
	}
	t.retryAt = now.Add(t.backoff)
	t.err, t.errAt = err.Error(), now
}

func (t *target) succeeded(now time.Time, text string) {
	t.applied, t.lastWrite, t.backoff, t.retryAt, t.err, t.noSpot = text, now, 0, time.Time{}, "", false
}
