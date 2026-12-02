# Recap

A summary of a stretch of listening at `/recap`, in the spirit of Spotify Wrapped or Apple Music Replay, with images to share. Code: `internal/stats/recap.go` (data) and `web/src/recap` (page, tiles, share images).

## Periods

| Period | Covers | Compared with |
|---|---|---|
| Last week | The last full week, Monday to Sunday | The week before |
| Last month | The last full calendar month | The month before |
| Last year | The last full calendar year | The year before |
| This year | 1 January to today | Last year, 1 January to the same date |
| All time | The first listen to today | Nothing |
| Custom | Any range of whole days | The same number of days just before |

Days are the viewer's: the page sends the browser's time zone, and the server works out each period's bounds in it, across daylight-saving changes. Plays by day and by hour are bucketed by UTC hour first, so in zones offset by a part hour (India, Nepal) a play within that part hour of midnight can land on the next or previous day.

The picked period goes in the URL (`?period=last_year`, or `?period=custom&from=2026-03-01&to=2026-03-31`), so a link opens the same recap.

## What it shows

- Stats: minutes, plays, artists and tracks, each with its change against the previous period; the busiest day; the longest run of days with a listen.
- Top lists: the five most played artists, tracks and albums, with play counts.
- Plays over time: by day for periods up to 62 days, by month beyond that; and by hour of the day.
- Discoveries: artists and tracks whose first listen ever falls in the period, with the most played of them. Only matched listens count, since an unmatched name may be an artist already heard under another spelling. All time has no discoveries, as everything would be one.

Counting follows the rest of the site: artists by primary credit, unmatched listens grouped by their raw names.

Each recap is cached until a new listen arrives or five minutes pass, so an edit or merge can take up to five minutes to show.

## Layout

The page is a tile grid like the home page, edited the same way: the rail's edit button on `/recap` opens it, and tiles move, resize, get added and get removed. The tiles are stats (pick which), top list (artists, tracks or albums), plays over time, plays by hour and discoveries, plus text and separators.

The layout is stored in the page document under `recap`, beside the home page's tiles, so Done saves both. Until it's first changed the default layout stands in. The theme is shared with the home page; Personalize on the recap page shows only the theme, and its Reset layout button restores the default recap layout. Phones show the tiles in reading order, and each tile can be hidden there.

The period picker sits above the grid rather than in a tile, so visitors always have it.

## Visibility

Recap is its own visibility section, `recap`, public by default. The settings screen has no visibility switches yet, so it's set through the API: `PUT /api/v1/admin/settings/visibility` with `{"sections": {"recap": false}}`. When it's off, visitors get "This is private.", the rail and tab bar drop the Recap link, and `/api/v1/recap` answers 404. Signed in, you always see it.

## Share images

The Share button opens a sheet of portrait cards, 1080 × 1920 PNGs:

| Card | Shows |
|---|---|
| Overview | Top four artists' pictures, minutes and plays, top five artists and tracks |
| Minutes | Minutes listened and its change, with plays, artists and tracks |
| Top artist | The top artist's picture and plays, then numbers two to five |
| Top tracks | The top track's cover and the top five |
| Top albums | The top four covers and the top five |
| Discoveries | New artists and tracks, with the top new ones |

A card with nothing to show is left out. Each card can use the page theme's background, a dark style or a light one, and can carry a link back to the recap page. Phones that can share files get Share and Share all through the system share sheet; elsewhere the cards download.

Cards are drawn on a canvas in the browser. Artwork comes from `/api/v1/art` on the same site, which keeps the canvas exportable; an image from another origin would block the export.

## API

`GET /api/v1/recap`; see [api.md](api.md).
