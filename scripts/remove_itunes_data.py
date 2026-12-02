#!/usr/bin/env python3
"""Remove iTunes Search data from a Younithm database.

Stop Younithm first, and remove YOUNITHM_ENABLE_ITUNES from its environment.

    python3 scripts/remove_itunes_data.py /path/to/config            # preview only
    python3 scripts/remove_itunes_data.py /path/to/config --apply    # back up, then remove

Plays are never deleted, and the names they were submitted with never change.
Track lengths and track numbers are kept: the database doesn't record which
catalogue they came from.
"""

import argparse
import datetime
import pathlib
import sqlite3
import sys


def norm(s):
    """Same as identity.Norm in Younithm."""
    return " ".join((s or "").lower().split())


def clean(db):
    """Do the removal inside the caller's transaction and return what changed."""
    report = {}

    def run(label, sql, args=()):
        n = db.execute(sql, args).rowcount
        report[label] = report.get(label, 0) + n

    def ids(sql):
        return [row[0] for row in db.execute(sql)]

    # Work out what is affected while the iTunes rows still exist.
    db.execute("""CREATE TEMP TABLE hit AS SELECT entity_type, entity_id, provider_id, status
                  FROM external_link WHERE provider = 'itunes'""")

    # Every row a person's edit touched. An edit is filed under one track, play
    # or album, but can change others: adding a track to an album is filed under
    # the track.
    db.execute("""CREATE TEMP TABLE by_hand AS
        SELECT json_extract(j.value, '$.t') AS tbl,
               COALESCE(json_extract(j.value, '$.k.id'), json_extract(j.value, '$.r.id')) AS id,
               COALESCE(json_extract(j.value, '$.k.release_id'), json_extract(j.value, '$.r.release_id')) AS release_id
        FROM edit_log e, json_each(CASE side.n WHEN 1 THEN e.before_json ELSE e.after_json END) j,
             (SELECT 1 AS n UNION ALL SELECT 2) side
        WHERE e.actor NOT IN ('matching', 'cleanup')""")

    # Names learned from an applied iTunes match: a title that only iTunes used.
    stale_aliases = []
    for rec, title, itunes_title in db.execute("""
            SELECT h.entity_id, r.title, json_extract(s.raw_json, '$.Title')
            FROM hit h JOIN recording r ON r.id = h.entity_id
            JOIN provider_snapshot s ON s.provider = 'itunes' AND s.provider_id = h.provider_id
              AND s.kind = 'recording' AND s.status = 'ok'
            WHERE h.entity_type = 'recording' AND h.status <> 'candidate'""").fetchall():
        known = {norm(title)}
        known.update(norm(t) for (t,) in db.execute(
            "SELECT raw_title FROM scrobble WHERE recording_id = ?", (rec,)))
        known.update(norm(t) for (t,) in db.execute("""
            SELECT json_extract(s.raw_json, '$.Title') FROM external_link l
            JOIN provider_snapshot s ON s.provider = l.provider AND s.provider_id = l.provider_id
              AND s.kind = 'recording' AND s.status = 'ok'
            WHERE l.entity_type = 'recording' AND l.entity_id = ? AND l.provider <> 'itunes'
              AND l.status <> 'candidate'""", (rec,)))
        learned = norm(itunes_title)
        if learned and learned not in known:
            stale_aliases += [i for i, key in db.execute(
                "SELECT id, raw_string FROM alias WHERE kind = 'recording' AND entity_id = ?", (rec,))
                if key.split("\x1f")[-1] == learned
                and not db.execute("SELECT 1 FROM by_hand WHERE tbl = 'alias' AND id = ?", (i,)).fetchone()]

    # Albums created from an iTunes answer also got the iTunes album id saved as
    # an Apple Music id. Take those copies, unless a play or a real Apple Music
    # answer names the same id.
    twins = ids("""
        SELECT a.id FROM external_link a
        JOIN hit h ON h.entity_type = 'release' AND h.entity_id = a.entity_id AND h.provider_id = a.provider_id
        WHERE a.entity_type = 'release' AND a.provider = 'apple' AND a.match_method = 'submitted_id'
          AND a.status = 'auto' AND a.pinned = 0
          AND NOT EXISTS (SELECT 1 FROM scrobble s WHERE s.release_id = a.entity_id
                          AND instr(COALESCE(s.raw_payload, ''), a.provider_id) > 0)
          AND NOT EXISTS (SELECT 1 FROM provider_snapshot p, json_each(p.raw_json, '$.Releases') j
                          WHERE p.provider IN ('apple', 'apple.track') AND p.kind = 'recording' AND p.status = 'ok'
                            AND json_extract(j.value, '$.ProviderID') = a.provider_id)""")

    # Tracks to match again without iTunes.
    db.execute("""CREATE TEMP TABLE affected AS
        SELECT entity_id AS id FROM hit WHERE entity_type = 'recording'
        UNION SELECT rr.recording_id FROM recording_release rr
              JOIN hit h ON h.entity_type = 'release' AND h.entity_id = rr.release_id""")

    report["Suggestions removed from the Matches tab"] = db.execute(
        "SELECT COUNT(*) FROM hit WHERE entity_type = 'recording' AND status = 'candidate'").fetchone()[0]
    report["Applied iTunes matches removed"] = db.execute(
        "SELECT COUNT(*) FROM hit WHERE entity_type = 'recording' AND status <> 'candidate'").fetchone()[0]

    run("iTunes ids removed (tracks, albums, artists)",
        "DELETE FROM external_link WHERE provider = 'itunes'")
    for link in twins:
        run("iTunes album ids saved as Apple Music, removed", "DELETE FROM external_link WHERE id = ?", (link,))
    for alias in stale_aliases:
        run("Alternate titles learned from iTunes, removed", "DELETE FROM alias WHERE id = ?", (alias,))

    # A cover on an album with no Spotify or Apple Music id may be from iTunes,
    # which is asked before MusicBrainz. Clear it so it is fetched again.
    covered = """id IN (SELECT entity_id FROM hit WHERE entity_type = 'release')
        AND NOT EXISTS (SELECT 1 FROM external_link l WHERE l.entity_type = 'release'
                        AND l.entity_id = release.id AND l.provider IN ('spotify', 'apple'))"""
    db.execute(f"DELETE FROM artwork_try WHERE entity_type = 'release' AND entity_id IN (SELECT id FROM release WHERE {covered})")
    run("Album covers cleared to be fetched again",
        f"UPDATE release SET artwork_path = NULL WHERE artwork_path IS NOT NULL AND {covered}")

    # Albums that exist only because of iTunes: no id from anywhere else, no play
    # that named an album, and no change made by hand.
    orphans = ids("""
        SELECT r.id FROM release r
        WHERE r.id IN (SELECT entity_id FROM hit WHERE entity_type = 'release')
          AND r.image_override IS NULL
          AND NOT EXISTS (SELECT 1 FROM external_link l WHERE l.entity_type = 'release' AND l.entity_id = r.id)
          AND NOT EXISTS (SELECT 1 FROM scrobble s WHERE s.release_id = r.id AND trim(COALESCE(s.raw_album, '')) <> '')
          AND NOT EXISTS (SELECT 1 FROM edit_log e WHERE e.entity_type = 'release' AND e.entity_id = r.id
                          AND e.actor NOT IN ('matching', 'cleanup'))
          AND NOT EXISTS (SELECT 1 FROM by_hand h WHERE h.release_id = r.id OR (h.tbl = 'release' AND h.id = r.id))""")
    for rel in orphans:
        tracks = [t for (t,) in db.execute("SELECT recording_id FROM recording_release WHERE release_id = ?", (rel,))]
        db.execute("UPDATE scrobble SET release_id = NULL WHERE release_id = ?", (rel,))
        db.execute("DELETE FROM recording_release WHERE release_id = ?", (rel,))
        db.execute("DELETE FROM release_artist WHERE release_id = ?", (rel,))
        for table, kind, col in [("alias", "kind", "entity_id"), ("search_name", "kind", "entity_id"),
                                 ("alias_rejection", "kind", "entity_id"), ("entity_name", "entity_type", "entity_id"),
                                 ("artwork_try", "entity_type", "entity_id"), ("link_rejection", "entity_type", "entity_id")]:
            db.execute(f"DELETE FROM {table} WHERE {kind} = 'release' AND {col} = ?", (rel,))
        for table in ("merge_candidate", "merge_rejection"):
            db.execute(f"DELETE FROM {table} WHERE kind = 'release' AND (entity_id = ?1 OR other_id = ?1)", (rel,))
        for t in tracks:  # a track that lost its main album gets another one
            db.execute("""UPDATE recording_release SET is_primary = 1
                WHERE recording_id = ?1
                  AND release_id = (SELECT MIN(release_id) FROM recording_release WHERE recording_id = ?1)
                  AND NOT EXISTS (SELECT 1 FROM recording_release WHERE recording_id = ?1 AND is_primary = 1)""", (t,))
        run("Albums created only from iTunes, removed", "DELETE FROM release WHERE id = ?", (rel,))

    run("Possible duplicates raised by an iTunes id, removed",
        "DELETE FROM merge_candidate WHERE reason = 'same itunes id'")
    run("Rejected iTunes suggestions forgotten", "DELETE FROM link_rejection WHERE provider = 'itunes'")
    run("iTunes names removed", "DELETE FROM entity_name WHERE provider = 'itunes'")
    run("iTunes search names removed", "DELETE FROM search_name WHERE provider = 'itunes'")
    run("Cached iTunes responses removed",
        "DELETE FROM provider_snapshot WHERE provider = 'itunes' OR provider LIKE 'itunes.%'")

    now = datetime.datetime.now(datetime.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.000Z")
    run("Tracks queued to be matched again", """UPDATE enrichment_job
        SET status = 'queued', attempts = 0, last_error = NULL, next_attempt_at = ?1, updated_at = ?1
        WHERE recording_id IN (SELECT id FROM affected)""", (now,))

    db.execute("DROP TABLE hit")
    db.execute("DROP TABLE affected")
    db.execute("DROP TABLE by_hand")
    return report


def main():
    p = argparse.ArgumentParser(description="Remove iTunes Search data from a Younithm database.")
    p.add_argument("path", help="Younithm config folder, or the path to younithm.db")
    p.add_argument("--apply", action="store_true", help="make the changes (default: preview only)")
    args = p.parse_args()

    path = pathlib.Path(args.path).expanduser()
    if path.is_dir():
        path = path / "younithm.db"
    if not path.is_file():
        sys.exit(f"No database at {path}")

    db = sqlite3.connect(path.resolve().as_uri() + "?mode=rw", uri=True, isolation_level=None, timeout=10)
    db.execute("PRAGMA foreign_keys = ON")

    if args.apply:
        stamp = datetime.datetime.now().strftime("%Y%m%d-%H%M%S")
        backup = path.with_name(f"younithm-before-itunes-removal-{stamp}.db")
        copy = sqlite3.connect(backup)
        db.backup(copy)
        copy.close()
        print(f"Backup saved to {backup}\n")

    db.execute("BEGIN IMMEDIATE")
    try:
        report = clean(db)
        broken = db.execute("PRAGMA foreign_key_check").fetchall()
        if broken:
            raise RuntimeError(f"foreign key check failed: {broken[:5]}")
    except BaseException:
        db.execute("ROLLBACK")
        raise
    db.execute("COMMIT" if args.apply else "ROLLBACK")
    db.close()

    for label, n in report.items():
        print(f"{n:>7}  {label}")
    print("\nDone. Start Younithm again." if args.apply
          else "\nPreview only, nothing changed. Run again with --apply to make these changes.")


if __name__ == "__main__":
    main()
