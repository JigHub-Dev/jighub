-- +goose Up
-- Rastro de eliminar un texto de revisión (conv/purga_resenas.go): cuándo y quién, nunca el texto. Cada texto tiene su autor:
-- el resumen, quien revisó; la resolución, quien la escribió.
-- jighub:compatible: columnas nuevas que admiten nulos; el binario anterior no las lee ni las escribe.
ALTER TABLE land_reviews ADD COLUMN body_purged_at timestamptz, ADD COLUMN body_purged_by text,
    ADD COLUMN body_purged_by_id uuid REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN resolution_purged_at timestamptz, ADD COLUMN resolution_purged_by text,
    ADD COLUMN resolution_purged_by_id uuid REFERENCES users (id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE land_reviews DROP COLUMN body_purged_at, DROP COLUMN body_purged_by, DROP COLUMN body_purged_by_id,
    DROP COLUMN resolution_purged_at, DROP COLUMN resolution_purged_by, DROP COLUMN resolution_purged_by_id;
