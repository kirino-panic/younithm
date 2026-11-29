# Scrobbling Apple Music plays to Younithm

Younithm takes ListenBrainz-format scrobbles. Each play is one POST.

## Request

```
POST <younithm-url>/1/submit-listens
Authorization: Token <token>
Content-Type: application/json
```

```json
{
  "listen_type": "single",
  "payload": [{
    "listened_at": 1764000000,
    "track_metadata": {
      "artist_name": "Artist A & Artist B",
      "track_name": "Song",
      "release_name": "Album - Single",
      "additional_info": {
        "origin_url": "https://music.apple.com/us/album/album-single/123?i=456",
        "isrc": "USRC12345678",
        "duration_ms": 213000,
        "music_service": "music.apple.com",
        "submission_client": "my-apple-scrobbler",
        "submission_client_version": "1.0",
        "artist_names": ["Artist A", "Artist B"],
        "artist_credits": [
          {"name": "Artist A", "apple_id": "111", "join_phrase": " & "},
          {"name": "Artist B", "apple_id": "222"}
        ],
        "release_artist_credits": [
          {"name": "Artist A", "apple_id": "111"}
        ]
      }
    }
  }]
}
```

Success is `200 {"status":"ok","accepted":1,"duplicates":0}`. A `401` means the token is wrong.

## Fields

| Field | Source (MusicKit catalog song) | Notes |
|---|---|---|
| `listened_at` | when the play started | Integer Unix seconds |
| `artist_name` | `artistName` | Required. The display string, sent as is |
| `track_name` | `name` | Required |
| `release_name` | `albumName` | Send as is; don't strip " - Single" / " - EP" |
| `origin_url` | `url` | **Most important.** Younithm reads the album id from `/album/<name>/<id>` and the song id from `?i=<id>`. Use the album URL form so both are present |
| `isrc` | `isrc` | Fallback key |
| `duration_ms` | `durationInMillis` | Integer |
| `music_service` | always `"music.apple.com"` | |
| `submission_client` | your app's name | Shown as the scrobble's source. Put the version in `submission_client_version`, not here |
| `artist_names` | names from `artist_credits`, same order | For other ListenBrainz servers; Younithm prefers `artist_credits`. Omit when you have no artist list |
| `artist_credits` | the song's `artists` relationship | See below |
| `release_artist_credits` | the album's `artists` relationship | Same shape. Only for the album's own artists, not the track's |

Leave a key out when you have no value. Don't send empty strings.

## Artist credits

`artist_credits` and `release_artist_credits` are a Younithm extension. Real ListenBrainz and older Younithm versions ignore them, so always send the standard fields as well.

Each entry is one artist, holding that artist's own ids, so ids never depend on list order:

| Key | Required | Value |
|---|---|---|
| `name` | yes | The artist's name, from the artist object's `attributes.name` |
| `apple_id` | no | The artist object's `id` (a URL also works) |
| `join_phrase` | no | Text shown after this artist, e.g. `" & "`. Spaces are kept |
| `spotify_id`, `mbid` | no | Other catalogues' ids, if known |

Getting them:

- Track artists: `GET /v1/catalog/{storefront}/songs/{songId}?include=artists`, then read `relationships.artists.data`.
- Album artists: `GET /v1/catalog/{storefront}/albums/{albumId}?include=artists`, same place.
- Always pass `include=artists`. Without it Apple returns the artists as ids only, with no names, and Younithm ignores a list without names.
- The `artists` relationship is optional in Apple's schema and holds at most 10 artists. When it's missing or empty, leave the credit list out; the scrobble still works from the standard fields.

Apple doesn't give join phrases. Leave them out and Younithm separates the artists with commas. The list may not match `artistName` exactly (a featured artist can be in one and not the other); that's fine.

If any entry has no `name`, Younithm ignores the whole list and falls back to `artist_names` and `artist_name`. An Apple artist id only matches an existing artist whose name also agrees.

## Flow per play

1. Get the play (recently played, or Music.app on a Mac).
2. Find its catalog song id: the id of a `songs` resource, or `playParams.catalogId` of a `library-songs` resource. Library ids (`i.xxxx`, Music.app persistent IDs) are useless to Younithm.
3. Fetch `GET /v1/catalog/{storefront}/songs/{catalogId}?include=artists` for `url`, `isrc`, `durationInMillis` and the track artists. Do this even when the play already looks complete: it's the reliable way to get catalog data and artists.
4. If you want album artists, take the album id from `url` and fetch `GET /v1/catalog/{storefront}/albums/{albumId}?include=artists`.
5. Build the payload. Leave out anything you couldn't get.

With no catalog match (uploads, local files), send names and duration only.

## Standard data first

The standard ListenBrainz fields (`artist_name`, `track_name`, `release_name`, `origin_url`, `isrc`, `duration_ms`, `artist_names`) make a complete, valid scrobble on their own. They work with real ListenBrainz and every Younithm version. The credit lists only add precision on top, and any server that doesn't know them ignores them.

Sent together, this matches what Spotify clients give Younithm:

| | Spotify clients | This format |
|---|---|---|
| Track id | `spotify_id` | song id in `origin_url` |
| Album id | `spotify_album_id` | album id in `origin_url` |
| Track artist ids | `spotify_artist_ids` (paired by list order) | `artist_credits` (paired by entry) |
| Album artist ids | `spotify_album_artist_ids` | `release_artist_credits` |
| ISRC | `isrc` | `isrc` |

## Rules

- **No UPCs.** Younithm fetches the album's barcode from Apple itself once it has the album id.
- **One play, one scrobble.** Apple's recently-played history has no timestamps, so record when you first saw each play and never send the same play twice. Younithm drops a scrobble as a duplicate only when the same artist and title already exist within a few seconds of `listened_at` (2 s by default), so a re-sent play with a different estimated time counts as a new play.
- **Backlog:** use `"listen_type": "import"` with up to 1000 listens in `payload`.
- **Now playing (optional):** same body with `"listen_type": "playing_now"`, exactly one listen, and **no** `listened_at`.
