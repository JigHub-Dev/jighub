-- +goose Up
-- La autoría la calcula jig (`blame`): ya no hay un número de versiones recorridas que guardar.
ALTER TABLE blame_cache DROP COLUMN versions;

-- +goose Down
ALTER TABLE blame_cache ADD COLUMN versions integer NOT NULL DEFAULT 0;
