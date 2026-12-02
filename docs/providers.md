# Providers and enrichment

Metadata comes from MusicBrainz, Spotify and Apple Music, using your own credentials or an explicitly enabled experimental Apple web connection. Nothing is sent to a provider you haven't set up. What enrichment writes, and why, is in [identity.md](identity.md).

## Providers

| Provider | Credentials | Notes |
|---|---|---|
| MusicBrainz | A contact (email or URL) | Sent in the User-Agent as `younithm/<version> ( <contact> )`. 1 request per second, shared across all callers. Skipped until a contact is set |
| Spotify | Client ID and secret | Client-credentials flow only |
| Apple Music | Team ID, key ID, `.p8` private key, or experimental web mode | The server signs a developer-token JWT or discovers the web player's catalog token |
| iTunes Search | None | Off unless `YOUNITHM_ENABLE_ITUNES=1`, and then used only while no Apple private key is saved and experimental web mode is disabled |

Credentials are entered under **Admin → Connections** and stored encrypted (see [security.md](security.md)). They are read on every call, so changes apply without a restart. Saving new provider keys queues every recording again after a 20 s pause. `MUSICBRAINZ_CONTACT` is a fallback; a contact saved in Connections wins.

### Experimental Apple Music web mode

In onboarding or **Admin → Connections → Apple Music**, enable **Authless (Experimental)** and connect. No developer credentials are needed. Existing connections can switch this mode on or off while keeping their saved developer credentials. Disabling web mode resumes developer authentication when those credentials are present; otherwise Apple Music is unconfigured. **Remove** deletes the flag and saved developer credentials.

This mode depends on Apple's website and may stop working without notice. It is an unofficial catalog-only connection, with no user library or playback access. The server fetches `music.apple.com/us/new`, discovers its current `/assets/index*.js` entry bundle, and selects an embedded ES256 JWT with issuer `AMPWebPlay`. It sends catalog requests to the existing Apple Music API with `Origin: https://music.apple.com`, emulating the web player's origin. The December 2, 2026 feasibility probe required this header; discovery of a token alone was insufficient. Technical acceptance does not establish permission for third-party reuse.

Only the opt-in flag (`apple.web_token_enabled=true`) is saved, through the existing encrypted settings API. Deleting that flag disables web mode. Discovered bearer tokens stay in memory and are never returned in connection responses. Tokens are cached for at most six hours and refreshed five minutes before their decoded expiration; decoding identifies candidates and does not verify signatures. Discovery is shared across concurrent calls, confined to the web origin, and bounded by response-size and request-time limits. Downloaded JavaScript is never executed.

A rejected token triggers one rediscovery; the same rejected token is not immediately sent again. Continued rejection or discovery failure causes at least a minute of backoff and a retryable enrichment error, rather than a missing-song result. Discovery rate limits with a longer `Retry-After` extend the backoff. Web mode takes precedence over saved developer credentials and suppresses the iTunes fallback; failures do not silently switch authentication modes.

The opt-in live provider smoke test is `YOUNITHM_TEST_APPLE_WEB=1 go test ./internal/providers/apple -run TestWebLiveCatalog -v`. Normal tests use synthetic tokens and local HTTP servers.

MusicBrainz answers `503` when the rate is exceeded. The client honours `Retry-After` when present, otherwise waits 5 s, and handles both 503 and 429.

## Packages

| Package | Role |
|---|---|
| `internal/providers` | `Provider` interface, optional lookups (ISRC, album, barcode, release tracks, track id), ordered registry, shared limiter, errors |
| `internal/providers/musicbrainz`, `spotify`, `apple`, `itunes` | Stateless clients; they never touch the database |
| `internal/providers/match` | The matching ladder, normalisation and scoring |
| `internal/providers/snapshot` | `provider_snapshot` cache with positive and negative entries |
| `internal/enrich` | Queue, worker, review endpoints, names pass |

## Enrichment

Every recording is queued, most-played first. For each one:

1. **Held ids.** Each provider is asked about the ids the recording holds. This yields ISRCs, credits, albums, album artists, dates and release groups.
2. **Missing providers.** For providers it holds no id for, the ladder runs: ISRC lookup, then the tracklist of the album in that catalogue, then a search that loosens step by step.
3. **Write back.** Links, aliases and gap fills are applied by the rules in [identity.md](identity.md).

A recording with nothing left to try is marked `no_match`. One waiting on a provider that isn't connected stays queued until it is.

### The ladder

- **ISRC.** Several MusicBrainz recordings can share one ISRC. When exactly one is on a release from the listen's album date, it wins.
- **Album tracklist.** When the listen named an album, or a person linked it, in MusicBrainz, Spotify or Apple Music, that catalogue's tracklist for it is read (one request per page, cached 30 minutes) and a track that reads like the listen is linked as an id-backed match. Each catalogue uses only its own album ids. Album links matching found itself are not used, since they may be another edition. A lone ISRC hit on another album of the same catalogue no longer settles it: the album's tracklist is read too, and its track wins. Linking an album by hand queues its tracks again. A link matching chose itself (by ISRC, lookup or name) that the tracklist proves is not on that album is replaced by the album's own track; links a person set or the listen named are kept, and an unreadable tracklist proves nothing.
- **Search.** Run only while nothing worth a candidate has been found: title, artist and album as exact phrases; then without the album and without feature or remaster tags; then, on MusicBrainz, looser word searches (artist + album, title + album, title + artist). Every result is pooled and scored the same way, so a looser query finds more but never links on less.
- **Corroboration.** Duration within 3 s and the album's release date confirm a match. Dates compare at the coarser precision (`2025` agrees with `2025-11-14`).
- **MusicBrainz track ids.** Some exports send a track id where a recording id belongs. When a held id isn't found as a recording, a track-id lookup resolves it and the real recording id is linked beside it.
- **Reissued Apple songs.** Old Apple exports hold song ids Apple no longer knows, since a reissue moves a song to a new id. When a held Apple id isn't found, Apple's `filter[equivalents]` is asked for it, one id per request, and only a single answer is taken. That answer is sometimes another version (a remaster, a re-recording, the album cut of a single), so it counts only when an album one of the track's plays named holds the answer's Apple album id. Then it counts as the id the listen named: its credits replace the artist string, its ISRC is linked, and if another recording already holds the song, the two are merged once ISRC and length agree. Otherwise the id stays unresolved and none of the answer's ISRC, album, length or credits reach the track. The answer is cached apart (`apple.track.unproven`) and counts as soon as such an album turns up. Until then it waits in Review's **Apple Music** tab, beside the albums the plays named: **Link** links it as the id the listen named (confirmed and pinned, so its credits, ISRC and album follow, and a track that already holds the song is flagged to merge), and **Don't link** rejects it for that track for good.
- **Apple dates.** Apple reports a song's own date, not the album's, so the album date is fetched separately.

### Consent and candidates

Fuzzy matches are linked automatically only for recordings whose import gave fuzzy consent. Otherwise they are offered as candidates in **Admin → Review**. Exceptions are matches backed by an id: a track found on the release the listen named, or a lone candidate that reads exactly like the listen. Confirmed and automatic links are never rewritten by a later scan.

### High-precision mode

Off by default (`GET/PUT /api/v1/admin/matching`). For a recording with a Spotify or Apple id, the album's barcode finds the MusicBrainz release, and the track at the same disc and position is the match. It links only when exactly one release carries the barcode, durations agree, and ISRCs agree when both sides list them. Anything else falls back to the ladder. It applies to recordings matched from then on.

### Names in preferred languages

When the queue is idle (after an import, every 10 minutes, or when a language is added), the names pass:

- **Links artists across catalogues** using cached track answers. When two catalogues' credits for the same track leave exactly one unknown artist on each side, and one of them is ours by id, the other is linked to it.
- **Fetches names** for each preferred language: MusicBrainz aliases with that locale, Apple Music names from a storefront that supports the language, and Spotify names via `Accept-Language`. Each is stored per source in `entity_name`.
- **Imports MusicBrainz aliases for search.** Every alias of an artist holding a MusicBrainz id (search hints and names with no language included, legal names left out) is stored as a search-only name (`search_name`), once per id and artist (`alias_import`). A name a person removed, or made a matching alias of the artist, is not added again. The library search, the artist picker and the merge search find the artist under those names. Listens are never matched by them: alias lists hold short and shared names ("icy") and other projects' names. Names go when the artist no longer holds the id, and an id two of our artists hold is skipped.

The display name follows the source order chosen under display naming: the first source with a name wins, in the first preferred language it has. A hand rename always wins.

## Review endpoints

All under `/api/v1/admin`, admin session required.

| Endpoint | Does |
|---|---|
| `GET /review` | Candidate links, newest first (`after_id`, `limit`) |
| `POST /review/links/{id}/confirm` | Confirm a candidate |
| `POST /review/links/{id}/reject` | Reject a candidate |
| `POST /review/recordings/{id}/rematch` | Queue a recording again |
| `POST /review/recordings/{id}/link` | Link a provider URL by hand, `{"url": ...}` |
| `GET /review/equivalents` | Retired Apple ids whose equivalent no album proves |
| `POST /review/equivalents/accept` | Take the song for the track, `{"recording_id", "song_id"}` |
| `POST /review/equivalents/reject` | Never take it for the track, same body |
| `GET /enrichment` | Queue counts by status, `review_pending` (candidates and equivalents) and `equivalents_pending` |
| `POST /enrichment/requeue` | Queue every recording again |
| `GET`/`PUT /matching` | High-precision mode |
| `POST /connections/{provider}/check` | Test stored credentials, or `{"values": {...}}` without storing them |
