-- +goose Up
-- La ficha de un issue lista los que se cerraron como duplicado suyo.
CREATE INDEX issues_duplicate_of_idx ON issues (project_id, duplicate_of) WHERE duplicate_of IS NOT NULL;

-- +goose Down
DROP INDEX issues_duplicate_of_idx;
