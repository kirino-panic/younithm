-- +goose Up
-- Matching now moves a track off an album of another artist that it joined
-- by title alone, once the album's tracklist proves it is not there. Tracks
-- whose catalogue answer lists none of their album's ids of that catalogue run
-- once more so the check can look.
UPDATE enrichment_job SET status = 'queued', attempts = 0, last_error = NULL,
  next_attempt_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE status IN ('done', 'failed') AND recording_id IN (
  SELECT rr.recording_id FROM recording_release rr
  JOIN external_link tl ON tl.entity_type = 'recording' AND tl.entity_id = rr.recording_id
    AND tl.status IN ('auto', 'confirmed') AND tl.match_method IN ('submitted_id', 'submitted_mbid', 'isrc', 'lookup', 'manual')
  JOIN provider_snapshot ps ON ps.provider = tl.provider AND ps.provider_id = tl.provider_id AND ps.kind = 'recording' AND ps.status = 'ok'
  WHERE EXISTS (SELECT 1 FROM external_link rl WHERE rl.entity_type = 'release' AND rl.entity_id = rr.release_id AND rl.provider = tl.provider)
    AND NOT EXISTS (SELECT 1 FROM json_each(ps.raw_json, '$.Releases') j
      JOIN external_link rl ON rl.entity_type = 'release' AND rl.entity_id = rr.release_id AND rl.provider = tl.provider
      WHERE json_extract(j.value, '$.ProviderID') = rl.provider_id));

-- +goose Down
SELECT 1;
