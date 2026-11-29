-- +goose Up
-- A pair a person said are two different entries. Matching never flags or
-- merges it again; the editor writes and undoes these rows.
CREATE TABLE merge_rejection (
    kind       TEXT NOT NULL CHECK (kind IN ('artist', 'recording', 'release')),
    entity_id  INTEGER NOT NULL,
    other_id   INTEGER NOT NULL,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ', 'now')),
    PRIMARY KEY (kind, entity_id, other_id)
);

-- Every writer of merge_candidate stores the lower id first; a kept-apart
-- pair is silently skipped whoever flags it.
-- +goose StatementBegin
CREATE TRIGGER merge_candidate_kept_apart BEFORE INSERT ON merge_candidate
WHEN EXISTS (SELECT 1 FROM merge_rejection r WHERE r.kind = NEW.kind
  AND ((r.entity_id = NEW.entity_id AND r.other_id = NEW.other_id) OR (r.entity_id = NEW.other_id AND r.other_id = NEW.entity_id)))
BEGIN
  SELECT RAISE(IGNORE);
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER IF EXISTS merge_candidate_kept_apart;
DROP TABLE IF EXISTS merge_rejection;
