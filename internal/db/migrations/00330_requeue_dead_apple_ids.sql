-- +goose Up
-- Apple song ids that Apple stopped knowing (reissues) now resolve through
-- Apple's equivalents filter. Tracks whose Apple id came back "not found" run
-- once more, so the song that replaced it sets their artists and ISRC.
UPDATE enrichment_job SET status = 'queued', attempts = 0, last_error = NULL,
  next_attempt_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now'), updated_at = strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
WHERE status IN ('done', 'failed') AND recording_id IN (
  SELECT l.entity_id FROM external_link l
  JOIN provider_snapshot s ON s.provider = 'apple' AND s.provider_id = l.provider_id AND s.kind = 'recording'
  WHERE l.entity_type = 'recording' AND l.provider = 'apple' AND l.match_method = 'submitted_id' AND s.status = 'not_found');

-- +goose Down
SELECT 1;
