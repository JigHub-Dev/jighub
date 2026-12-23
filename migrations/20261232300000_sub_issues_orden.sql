-- +goose Up
-- Orden de los sub-issues dentro de su padre. 0 es «sin ordenar»: esos se listan por número, como hasta ahora.
ALTER TABLE issue_parents ADD COLUMN position integer NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE issue_parents DROP COLUMN position;
