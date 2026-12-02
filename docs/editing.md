# Editing

Fix a single scrobble, an entity everywhere, or merge duplicates, with every change undoable. Code: `internal/edit`. All endpoints are admin-only; merge and bulk apply also need step-up.

## Model

- A scrobble's `raw_*` fields and `raw_payload` are never edited. What it points at (`recording_id`, `release_id`) and `played_at` are. The first edit of `played_at` saves the old value in `orig_played_at`.
- Display values come from the entities, so renaming a recording, artist or album changes every scrobble at once.
- Renaming keeps the old name as an alias, so future listens with that spelling still resolve.

## Edit log and undo

Every edit writes its row-level changes and one `edit_log` entry in the same transaction. `POST /edits/{id}/undo` replays the changes in reverse. It first checks that every changed column still holds what the edit left there; if not, it refuses with `409 undo_conflict` and lists the conflicts, writing nothing. An undo is itself logged, so undoing it redoes the original. Undoing a merge or bulk edit needs step-up.

## Merge

Merging A into B (same kind) moves A's scrobbles, credits, album memberships, links and aliases to B, deletes A, and adds A's names as aliases of B. One undoable entry.

A merge with `once` (the merge dialog's "Apply changes to all further scrobbles" switched off) moves what A has now but drops A's names, aliases and catalogue links instead of giving them to B, so a later listen named or linked like A makes a new entry.

## Split

Splitting artist A ("Danny Brown & Underscores") into artists B and C replaces A's credit on every track and album with B and C, in A's place in the credit list (an artist already credited there keeps its row), and deletes A. The join phrases between B and C come from the split; the last takes A's. A's name, display name and aliases become rules in `artist_split`, so later listens credited that way resolve to B and C. Merging B away repoints its rules; a one-time merge drops them. Logged with the merge scope, so it and its undo need step-up.

## Split a track by album

Two versions that share a title, such as a Vocaloid original and its sung release on a sister album, can end up as one track when they're joined by name. "Split into its own track" on one of the track's albums gives that album's version a new track. The new track takes the album and every play from it, the catalogue ids whose cached answer lists that album, the ISRCs that only those answers carry, and the aliases that only its plays were submitted under, so later listens with those ids or that artist string find it. Its artists are the album's (or the track's, if the album has none). The original keeps everything else and, counting as edited by hand, isn't touched by matching. A track's only album, with no plays elsewhere, can't be split, nor can an album none of its plays are on. Logged with the album scope, and undoable.

## Duplicates

Review's Duplicates tab lists track and album pairs flagged as maybe one: ids hint they are one, but not enough for matching to merge them. A track shows its albums, length and plays; an album shows its album artists, year, tracks and plays. **Merge** folds the newer (bottom) into the older (top). With Shift held it reads **Merge below** and folds the top into the bottom. **Keep apart** drops the flag and records the pair in `merge_rejection`, so matching never flags or merges it again. Both are undoable. A merge drops every flag naming the entry merged away.

Albums with one title (case, spacing and Apple's " - Single" or " - EP" aside) are flagged while matching is idle, unless their album artists share no one or their barcodes share none. A missing album artist or barcode never keeps a pair from being flagged.

## Delete

Deleting an entity deletes every scrobble of it. A track takes its scrobbles. An album takes the scrobbles played from it and the tracks that were only on it and have no scrobbles left. An artist takes the scrobbles of every track it is credited on, the tracks and albums credited to it alone, and its credit on shared ones; a scrobble left on a deleted album loses its album. Aliases, links and split rules go too, so a later listen with the same name makes a new entry. At most 50,000 scrobbles; logged as bulk, so it and its undo need step-up.

## Aliases

Aliases map a normalised name (lowercase, trimmed, collapsed whitespace) to an entity:

| Kind | Key |
|---|---|
| artist | name |
| recording | artist + title |
| release | title |

The resolver checks aliases before matching by name, at ingest and import. Aliases come from edits, merges and enrichment.

## Albums

A scrobble's album must be one its recording is on, unless the edit links it in the same step (`link_release`). Re-pointing a scrobble at a recording that isn't on its album drops the album. A recording's first album becomes primary. Removing a recording from its primary album promotes the earliest remaining one.

An album's release date takes a year, a year and month, or a full date (`2024`, `2024-05`, `2024-05-17`). Cleared, it is filled again from the catalogues.

"Apply to all tracks on album" credits every track on an album to the album's artists. It is one edit with one undo, and tracks already credited that way are left out. Enrichment treats each track it changed as edited by hand, so a catalogue's credits don't replace it.

## Other names

"Also known as" lists an entity's other names. A matching name (`alias`) sends listens under it to the entity and finds it in search. A search-only name (`search_name`) only finds it in search; names read from MusicBrainz start that way. Switching a name to matching fails when another entry already goes by it. "Add name" adds one by hand, as matching unless switched off; a name another entry goes by is added as search-only instead. A track's added name is a title, keyed with the track's first artist. Adding a removed name lifts the removal. Each name keeps its spelling as written (`display`), separate from the lowercased key it's matched by. Spellings come from what you type, then listens, the library's own names and the catalogues, and these only fill a missing spelling, never replace one. In the panel a name's spelling can be edited in place; only capitalization and spacing can change, since anything else is a different name. A removed name is recorded in `alias_rejection`, so no catalogue, listen or rescan adds it back. These edits are logged with the `alias` scope, which, like `link`, doesn't make a track count as edited by hand. Merges carry search names and removals to the kept entry; deletes and splits drop them.

## Bulk edit

Filter by any of `ids`, `from`, `to`, `source`, `raw_artist`, `raw_title`, `raw_album`, `recording_id`, `release_id`, `artist_id`, `unmatched`. Set `recording_id`, `release_id`, `link_release` or `shift_seconds`. Preview first; apply must send the preview's `expected_matched`, or it returns `409 count_changed`. Up to 50,000 rows, one log entry, one undo.

## Endpoints

Under `/api/v1/admin`.

| Endpoint | Does |
|---|---|
| `GET /edits` | History, newest first (`entity_type`, `entity_id`, `scope`, `before_id`, `limit`) |
| `GET /edits/{id}` | One entry with before and after |
| `POST /edits/{id}/undo` | Undo |
| `GET /scrobbles/{id}` | Raw and effective values |
| `PATCH /scrobbles/{id}` | `played_at`, `recording_id`, `release_id`, `link_release`, `new_recording`, `new_release`; absent means unchanged, `null` clears |
| `DELETE /scrobbles/{id}` | Delete; undo restores it |
| `POST /scrobbles/{id}/move-album` | `{release_id, link_release}` |
| `POST /scrobbles/bulk/preview` | `{filter, set}`: what would change; writes nothing |
| `POST /scrobbles/bulk/apply` | `{filter, set, expected_matched}` (step-up) |
| `PATCH /entities/{kind}/{id}` | Edit fields (`kind`: artist, recording, release); `drop_alias` skips keeping the old name |
| `PUT /entities/{kind}/{id}/artists` | Replace credits |
| `GET /entities/{kind}/{id}/aliases` | Other names, matching and search-only |
| `PUT /entities/{kind}/{id}/aliases` | `{name, search_only}` |
| `POST /entities/{kind}/{id}/aliases` | `{name, search_only}`; adds a name, and returns whether it ended up search-only |
| `PUT /entities/{kind}/{id}/aliases/spelling` | `{name, display}`; capitalization and spacing only |
| `POST /entities/{kind}/{id}/aliases/remove` | `{name}`; it stays removed |
| `POST /releases/{id}/apply-artists` | The album's artists onto every track on it |
| `POST /recordings/{id}/split-release` | `{release_id, artists?}`: that album's version becomes its own track |
| `GET /merge-pairs` | Track and album pairs flagged as maybe one, oldest first (`after_id`) |
| `POST /entities/{kind}/{id}/keep-apart` | `{other_id}`: never flag or merge the pair again |
| `POST /entities/{kind}/{id}/refresh` | Look a recording, or every recording on a release, up again; fills what's missing, like lengths. Not an edit |
| `PUT /entities/{kind}/{id}/links` | Link a provider URL |
| `DELETE /entities/{kind}/{id}/links/{provider}` | Remove a link |
| `POST`/`DELETE /entities/{kind}/{id}/image` | Upload or reset an image override |
| `POST /entities/{kind}/{id}/merge` | `{into, once}` (step-up) |
| `DELETE /entities/{kind}/{id}` | Delete with every scrobble of it (step-up) |
| `POST /artists/{id}/split` | `{artists}`: two or more, by `artist_id` or `name`, with `join_phrase` (step-up) |
| `GET /entities/{kind}/{id}/merge-candidates` | Likely duplicates of this entity |
| `GET /entities/{kind}/candidates` | Search for merge targets |
| `POST /recordings/{id}/releases` | Add to an album |
| `DELETE /recordings/{id}/releases/{release_id}` | Remove from an album |
| `PUT /recordings/{id}/primary-release` | `{release_id}` |
| `GET /search` | Find artists, recordings or releases by name (`kind`, `q`) |

`new_recording` (`{title, artists}`) points the scrobble at the existing recording with that title and exactly those artists, or creates one. `new_release` (a title) creates an album with the track's artists. Both are for single scrobbles only.
