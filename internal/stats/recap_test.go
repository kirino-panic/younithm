package stats

import (
	"testing"
	"time"
)

func TestResolvePeriod(t *testing.T) {
	utc := time.UTC
	wed := time.Date(2026, 6, 17, 12, 0, 0, 0, utc)
	for _, c := range []struct {
		name, from, to string
		now            time.Time
		want, prev     dateRange
	}{
		{"last_week", "", "", wed, dateRange{"2026-06-08", "2026-06-14"}, dateRange{"2026-06-01", "2026-06-07"}},
		// On a Monday, last week is the one that just ended.
		{"last_week", "", "", time.Date(2026, 6, 15, 0, 30, 0, 0, utc), dateRange{"2026-06-08", "2026-06-14"}, dateRange{"2026-06-01", "2026-06-07"}},
		{"last_month", "", "", wed, dateRange{"2026-05-01", "2026-05-31"}, dateRange{"2026-04-01", "2026-04-30"}},
		{"last_month", "", "", time.Date(2026, 1, 5, 0, 0, 0, 0, utc), dateRange{"2025-12-01", "2025-12-31"}, dateRange{"2025-11-01", "2025-11-30"}},
		{"last_year", "", "", wed, dateRange{"2025-01-01", "2025-12-31"}, dateRange{"2024-01-01", "2024-12-31"}},
		{"this_year", "", "", wed, dateRange{"2026-01-01", "2026-06-17"}, dateRange{"2025-01-01", "2025-06-17"}},
		{"custom", "2026-03-01", "2026-03-10", wed, dateRange{"2026-03-01", "2026-03-10"}, dateRange{"2026-02-19", "2026-02-28"}},
		{"custom", "2026-03-01", "2026-03-01", wed, dateRange{"2026-03-01", "2026-03-01"}, dateRange{"2026-02-28", "2026-02-28"}},
		// Any date picks its whole week, month or year.
		{"week", "2026-06-03", "", wed, dateRange{"2026-06-01", "2026-06-07"}, dateRange{"2026-05-25", "2026-05-31"}},
		{"month", "2026-02-14", "", wed, dateRange{"2026-02-01", "2026-02-28"}, dateRange{"2026-01-01", "2026-01-31"}},
		{"month", "2026-03-31", "", wed, dateRange{"2026-03-01", "2026-03-31"}, dateRange{"2026-02-01", "2026-02-28"}},
		{"year", "2024-07-01", "", wed, dateRange{"2024-01-01", "2024-12-31"}, dateRange{"2023-01-01", "2023-12-31"}},
		// One still running ends today and is compared up to the same point.
		{"week", "2026-06-17", "", wed, dateRange{"2026-06-15", "2026-06-17"}, dateRange{"2026-06-08", "2026-06-10"}},
		{"month", "2026-06-01", "", wed, dateRange{"2026-06-01", "2026-06-17"}, dateRange{"2026-05-01", "2026-05-17"}},
		{"year", "2026-01-01", "", wed, dateRange{"2026-01-01", "2026-06-17"}, dateRange{"2025-01-01", "2025-06-17"}},
	} {
		p, err := resolvePeriod(c.name, c.from, c.to, c.now, c.now, utc)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got, prev := dates(p.from, p.to), dates(p.prevFrom, p.prevTo); got != c.want || prev != c.prev {
			t.Errorf("%s at %s: %+v prev %+v, want %+v prev %+v", c.name, c.now, got, prev, c.want, c.prev)
		}
	}
}

func TestResolvePeriodTimeZones(t *testing.T) {
	la, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Skip("no tzdata")
	}
	// 03:00 UTC on New Year's Day is still the 31st in Los Angeles.
	p, _ := resolvePeriod("this_year", "", "", time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC), time.Time{}, la)
	if d := dates(p.from, p.to); d != (dateRange{"2025-01-01", "2025-12-31"}) {
		t.Errorf("this_year in LA: %+v", d)
	}
	// March spans the switch to daylight time: starts at UTC-8, ends at UTC-7.
	p, _ = resolvePeriod("last_month", "", "", time.Date(2026, 4, 10, 12, 0, 0, 0, time.UTC), time.Time{}, la)
	if w := p.cur(); w.from != "2026-03-01T08:00:00.000Z" || w.to != "2026-04-01T07:00:00.000Z" {
		t.Errorf("March in LA: %+v", w)
	}
	// A custom range over the switch is still counted in days.
	p, _ = resolvePeriod("custom", "2026-03-07", "2026-03-09", time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), time.Time{}, la)
	if d := dates(p.prevFrom, p.prevTo); d != (dateRange{"2026-03-04", "2026-03-06"}) {
		t.Errorf("custom over DST prev: %+v", d)
	}
}

func TestResolvePeriodRejects(t *testing.T) {
	now := time.Date(2026, 6, 17, 0, 0, 0, 0, time.UTC)
	for _, c := range [][3]string{
		{"", "", ""}, {"decade", "", ""},
		{"custom", "", ""}, {"custom", "2026-03-10", "2026-03-01"}, {"custom", "2026-3-1", "2026-03-02"},
		{"month", "", ""}, {"year", "2026-6", ""}, {"week", "2026-06-18", ""},
	} {
		if _, err := resolvePeriod(c[0], c[1], c[2], now, now, time.UTC); err == nil {
			t.Errorf("%v: want an error", c)
		}
	}
}

func TestRecap(t *testing.T) {
	h, d := setup(t) // "now" is 2026-06-15 12:00 UTC: last month is May
	exec(t, d, `INSERT INTO artist(id,name) VALUES (1,'Old Friend'),(2,'New Find')`)
	exec(t, d, `INSERT INTO recording(id,title,duration_ms) VALUES (1,'Old Song',1000),(2,'New Song',2000)`)
	exec(t, d, `INSERT INTO recording_artist(recording_id,artist_id) VALUES (1,1),(2,2)`)
	ins := `INSERT INTO scrobble(played_at,recording_id,raw_artist,raw_title) VALUES (?,?,?,?)`
	exec(t, d, ins, "2026-04-10T10:00:00.000Z", 1, "x", "x") // April: the previous period
	exec(t, d, ins, "2026-05-02T10:00:00.000Z", 1, "x", "x")
	exec(t, d, ins, "2026-05-03T10:00:00.000Z", 1, "x", "x")
	exec(t, d, ins, "2026-05-03T20:00:00.000Z", 2, "x", "x")
	exec(t, d, ins, "2026-05-04T10:00:00.000Z", 2, "x", "x")
	exec(t, d, ins, "2026-05-10T10:00:00.000Z", 2, "x", "x")
	exec(t, d, ins, "2026-05-20T10:00:00.000Z", nil, "Raw", "Loose")
	exec(t, d, ins, "2026-06-01T10:00:00.000Z", 2, "x", "x") // June: after the period

	var out recap
	if c := get(t, h, "/recap?period=last_month", &out); c != 200 {
		t.Fatalf("status %d", c)
	}
	if out.From != "2026-05-01" || out.To != "2026-05-31" || out.Previous == nil || *out.Previous != (dateRange{"2026-04-01", "2026-04-30"}) || out.TZ != "UTC" {
		t.Fatalf("dates %+v", out)
	}
	if out.Totals != (totals{Plays: 6, DistinctTracks: 3, DistinctArtists: 3, ListenedMS: 8000}) {
		t.Errorf("totals %+v", out.Totals)
	}
	if out.PreviousTotals == nil || out.PreviousTotals.Plays != 1 {
		t.Errorf("previous %+v", out.PreviousTotals)
	}
	if a := out.Top.Artists; len(a) != 3 || a[0].Name != "New Find" || a[0].Plays != 3 || a[2].Name != "Raw" {
		t.Errorf("top artists %+v", a)
	}
	ds := out.Discoveries
	if ds.Artists != 1 || ds.Tracks != 1 || len(ds.TopArtists) != 1 || ds.TopArtists[0].Name != "New Find" ||
		ds.TopArtists[0].Plays != 3 || ds.TopTracks[0].Name != "New Song" {
		t.Errorf("discoveries %+v", ds)
	}
	if out.PerHour[10] != 5 || out.PerHour[20] != 1 {
		t.Errorf("per hour %v", out.PerHour)
	}
	if out.BusiestDay == nil || *out.BusiestDay != (day{"2026-05-03", 2}) {
		t.Errorf("busiest %+v", out.BusiestDay)
	}
	if out.LongestStreak == nil || *out.LongestStreak != (streak{3, "2026-05-02", "2026-05-04"}) {
		t.Errorf("streak %+v", out.LongestStreak)
	}

	var all recap
	get(t, h, "/recap?period=all_time", &all)
	if all.From != "2026-04-10" || all.To != "2026-06-15" || all.Previous != nil || all.PreviousTotals != nil || all.Totals.Plays != 8 {
		t.Errorf("all time %+v", all)
	}

	var empty recap
	get(t, h, "/recap?period=custom&from=2020-01-01&to=2020-01-31", &empty)
	if empty.Totals.Plays != 0 || empty.BusiestDay != nil || empty.LongestStreak != nil ||
		empty.Top.Artists == nil || empty.Discoveries.TopArtists == nil {
		t.Errorf("empty %+v", empty)
	}
	for _, path := range []string{"/recap", "/recap?period=custom&from=2020-02-01&to=2020-01-01"} {
		if c := get(t, h, path, nil); c != 400 {
			t.Errorf("%s: %d", path, c)
		}
	}
}

func TestRecapCacheDropsOnNewListen(t *testing.T) {
	h, d := setup(t)
	ins := `INSERT INTO scrobble(played_at,raw_artist,raw_title) VALUES (?,?,?)`
	exec(t, d, ins, "2026-05-02T10:00:00.000Z", "A", "x")
	var out recap
	get(t, h, "/recap?period=last_month", &out)
	exec(t, d, ins, "2026-05-03T10:00:00.000Z", "A", "x")
	get(t, h, "/recap?period=last_month", &out)
	if out.Totals.Plays != 2 {
		t.Fatalf("cached after a new listen: %+v", out.Totals)
	}
}
