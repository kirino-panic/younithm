# Flashback

A summary of a stretch of listening at `/flashback`, in the spirit of Spotify Wrapped or Apple Music Replay, with images to share. Code: `internal/stats/recap.go` (data) and `web/src/recap` (page, tiles, share images).

## Periods

| Period | Covers | Compared with |
|---|---|---|
| Week | Any week, Monday to Sunday | The week before |
| Month | Any calendar month | The month before |
| Year | Any calendar year | The year before |
| All time | The first listen to today | Nothing |
| Custom | Any range of whole days | The same number of days just before |

A week, month or year that hasn't ended yet runs to today and is compared with the one before up to the same point, so 2026 so far is set against 2025 up to the same date. The page opens on last month.

Days are the viewer's: the page sends the browser's time zone, and the server works out each period's bounds in it, across daylight-saving changes. Plays by day and by hour are bucketed by UTC hour first, so in zones offset by a part hour (India, Nepal) a play within that part hour of midnight can land on the next or previous day.

The picked period goes in the URL, so a link opens the same one: `?period=year&at=2025-01-01` (a week, month or year by its first day; Month leaves out `period`), `?period=all_time`, or `?period=custom&from=2026-03-01&to=2026-03-31`.

## What it shows

- Stats: minutes, plays, artists and tracks, each with its change against the previous period; the busiest day; the longest run of days with a listen.
- Top lists: the ten most played artists, tracks and albums, with play counts.
- Plays over time: by day for periods up to 62 days, by month beyond that; and by hour of the day.
- Discoveries: artists and tracks whose first listen ever falls in the period, with the most played of them. Only matched listens count, since an unmatched name may be an artist already heard under another spelling. All time has no discoveries, as everything would be one.

Counting follows the rest of the site: artists by primary credit, unmatched listens grouped by their raw names.

Each recap is cached until a new listen arrives or five minutes pass, so an edit or merge can take up to five minutes to show.

## Layout

The page is a tile grid like the home page, edited the same way: the rail's edit button on `/recap` opens it, and tiles move, resize, get added and get removed. The tiles are stats (pick which), top list (artists, tracks or albums), plays over time, plays by hour and discoveries, plus text and separators.

The layout is stored in the page document under `recap`, beside the home page's tiles, so Done saves both. Until it's first changed the default layout stands in. The theme is shared with the home page; Personalize on the Flashback page shows only the theme, and its Reset layout button restores the default Flashback layout. Phones show the tiles in reading order, and each tile can be hidden there.

The period picker sits above the grid rather than in a tile, so visitors always have it. Arrows either side of the period's name step one week, month or year; the name opens a popover with shortcuts (this and last week, month and year) above tabs for Week (a calendar of weeks), Month (a year of months), Year, All time and Custom (two dates and Apply). Anything before the first listen or after today is greyed out. The header keeps one size whatever is picked. The Stats tile names what the changes are against: "−29% vs Oct", "vs 2025", "vs week before", or "vs before" for a custom range.

## Visibility

Flashback is its own visibility section, `recap`, public by default. The settings screen has no visibility switches yet, so it's set through the API: `PUT /api/v1/admin/settings/visibility` with `{"sections": {"recap": false}}`. When it's off, visitors get "This is private.", the rail and tab bar drop the Flashback link, and `/api/v1/recap` answers 404. Signed in, you always see it.

## Share images

The Share button opens a sheet of portrait cards, 1080 × 1920 PNGs:

| Card | Shows |
|---|---|
| Overview | Top artist, top album and top track as captioned artwork; plays and minutes; top five artists and tracks with plays |
| Top artists | The top ten, each with picture and plays |
| Top tracks | The top ten, each with cover, artist and plays |
| Top albums | The top ten, each with cover, artist and plays |

Every card has the owner's name and the period at the top ("Uni's November 2026"), their profile picture on the right when one is set, and "Younithm" at the bottom.

Entries in the share sheet leaves artists, tracks or albums out of the images: remove one and those behind it move up. A removal applies to every image with that list, covers only the entry removed (not an artist's tracks or albums), and lasts until the sheet closes. The page, the figures and Bluesky posts don't change. Each top list holds 50 entries to move up from.

A card with nothing to show is left out. Each card can use the page theme's background, a dark style or a light one, and can carry a link to the site. Cards always use Inter, whatever the theme's font.

An image background becomes a gradient on the card: the main colour of the image's top third and of its bottom third, dimmed like the page. An image on another site that doesn't allow reading it (CORS) can't be sampled, so its cards use the dark style; uploaded images always work.

Text is white or near-black, whichever reads better across the whole background. Where it still wouldn't read (a white-to-black gradient, say), that end of the background is darkened or lightened just enough, and an accent too faint for the icons is pulled toward the text colour. Names that don't fit are shortened by whole characters, so emoji and letters with marks stay intact, and right-to-left names get the ellipsis at their end. Totals too wide for their space shrink rather than being cut. Phones that can share files get Share and Share all through the system share sheet; elsewhere the cards download.

Cards are drawn on a canvas in the browser. Artwork comes from `/api/v1/art` on the same site, which keeps the canvas exportable; an image from another origin would block the export.

## API

`GET /api/v1/recap`; see [api.md](api.md).
