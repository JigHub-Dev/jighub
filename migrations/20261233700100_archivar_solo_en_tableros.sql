-- +goose Up
-- Archivar solo lo cerrado hace más de N días (docs/TABLEROS.md). 0: apagado, como siempre.
ALTER TABLE boards ADD COLUMN archive_after_days integer NOT NULL DEFAULT 0 CHECK (archive_after_days BETWEEN 0 AND 365);
-- Cuándo se devolvió a la vista un ítem archivado: el plazo vuelve a contar desde ahí.
ALTER TABLE board_items ADD COLUMN unarchived_at timestamptz;

-- +goose Down
ALTER TABLE board_items DROP COLUMN IF EXISTS unarchived_at;
ALTER TABLE boards DROP COLUMN IF EXISTS archive_after_days;
