-- +goose Up
-- An Apple equivalents answer counts only when an album one of the track's
-- plays named holds that answer's Apple album id (providers.md). Answers cached
-- before that rule, and the links they made, are undone where no such album
-- exists, and those tracks are matched again.
CREATE TEMP TABLE unproven AS
SELECT l.entity_id AS rec, s.provider_id AS old, json_extract(s.raw_json, '$.ProviderID') AS song, s.raw_json AS raw, s.fetched_at AS at
FROM provider_snapshot s
JOIN external_link l ON l.entity_type = 'recording' AND l.provider = 'apple' AND l.provider_id = s.provider_id AND l.status <> 'candidate'
WHERE s.provider = 'apple.track' AND s.kind = 'recording' AND s.status = 'ok'
  AND NOT EXISTS (SELECT 1 FROM scrobble sc
    WHERE sc.recording_id = l.entity_id AND trim(COALESCE(sc.raw_album, '')) <> ''
      AND EXISTS (SELECT 1 FROM external_link rl
        WHERE rl.entity_type = 'release' AND rl.entity_id = sc.release_id AND rl.provider = 'apple' AND rl.status IN ('auto', 'confirmed')
          AND rl.provider_id IN (SELECT json_extract(r.value, '$.ProviderID') FROM json_each(s.raw_json, '$.Releases') r)));

-- The answer's song id, linked as the listen's own when it resolved.
DELETE FROM external_link WHERE id IN (
  SELECT x.id FROM unproven u JOIN external_link x ON x.entity_type = 'recording' AND x.entity_id = u.rec AND x.provider = 'apple'
    AND x.provider_id = u.song AND x.match_method = 'submitted_id' AND x.status = 'auto' AND x.pinned = 0 AND x.created_at >= u.at);

-- Flags it raised against the recording holding the answer's song (or
-- redirected to it too): a "same apple id" pair is merged on its own once ISRC
-- and length agree. A pair that still shares an Apple id keeps its flag.
CREATE TEMP TABLE unproven_pair AS
SELECT m.id, u.rec, CASE WHEN m.entity_id = u.rec THEN m.other_id ELSE m.entity_id END AS other, u.song
FROM unproven u JOIN merge_candidate m ON m.kind = 'recording' AND m.reason = 'same apple id' AND u.rec IN (m.entity_id, m.other_id);
DELETE FROM merge_candidate WHERE id IN (
  SELECT p.id FROM unproven_pair p
  WHERE (EXISTS (SELECT 1 FROM external_link o WHERE o.entity_type = 'recording' AND o.entity_id = p.other AND o.provider = 'apple' AND o.provider_id = p.song)
      OR EXISTS (SELECT 1 FROM unproven u2 WHERE u2.rec = p.other AND u2.song = p.song))
    AND NOT EXISTS (SELECT 1 FROM external_link x
      JOIN external_link y ON y.entity_type = 'recording' AND y.entity_id = p.other AND y.provider = 'apple' AND y.provider_id = x.provider_id AND y.status <> 'candidate'
      WHERE x.entity_type = 'recording' AND x.entity_id = p.rec AND x.provider = 'apple' AND x.status <> 'candidate'));
DROP TABLE unproven_pair;

-- ISRCs only that answer carried.
DELETE FROM external_link WHERE id IN (
  SELECT x.id FROM unproven u
  JOIN json_each(u.raw, '$.ISRCs') i
  JOIN external_link x ON x.entity_type = 'recording' AND x.entity_id = u.rec AND x.provider = 'isrc' AND upper(x.provider_id) = upper(i.value)
    AND x.status = 'auto' AND x.pinned = 0 AND x.created_at >= u.at
  WHERE NOT EXISTS (SELECT 1 FROM external_link o
    JOIN provider_snapshot os ON os.provider = o.provider AND os.provider_id = o.provider_id AND os.kind = 'recording' AND os.status = 'ok'
    JOIN json_each(os.raw_json, '$.ISRCs') oi ON upper(oi.value) = upper(i.value)
    WHERE o.entity_type = 'recording' AND o.entity_id = u.rec AND o.provider <> 'isrc' AND o.status <> 'candidate'
      AND NOT (o.provider = 'apple' AND o.provider_id IN (u.old, u.song))));

-- The answer's album id, attached to an album of the track that no other
-- track's own answer puts it on.
DELETE FROM external_link WHERE id IN (
  SELECT x.id FROM unproven u
  JOIN json_each(u.raw, '$.Releases') r
  JOIN recording_release rr ON rr.recording_id = u.rec
  JOIN external_link x ON x.entity_type = 'release' AND x.entity_id = rr.release_id AND x.provider = 'apple'
    AND x.provider_id = json_extract(r.value, '$.ProviderID') AND x.status = 'auto' AND x.pinned = 0 AND x.created_at >= u.at
  WHERE NOT EXISTS (SELECT 1 FROM recording_release orr
    JOIN external_link o ON o.entity_type = 'recording' AND o.entity_id = orr.recording_id AND o.provider = 'apple' AND o.status <> 'candidate'
    JOIN provider_snapshot os ON os.provider = 'apple' AND os.provider_id = o.provider_id AND os.kind = 'recording' AND os.status = 'ok'
    JOIN json_each(os.raw_json, '$.Releases') orl ON json_extract(orl.value, '$.ProviderID') = x.provider_id
    WHERE orr.release_id = rr.release_id AND orr.recording_id <> u.rec));

-- The answer stays cached, but no longer as the song the id resolved to.
UPDATE provider_snapshot SET provider = 'apple.track.unproven'
WHERE provider = 'apple.track' AND kind = 'recording' AND provider_id IN (SELECT old FROM unproven);

UPDATE enrichment_job SET status = 'queued', attempts = 0, last_error = NULL,
  next_attempt_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE status <> 'running' AND recording_id IN (SELECT rec FROM unproven);

DROP TABLE unproven;

-- +goose Down
SELECT 1;
