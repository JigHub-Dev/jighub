-- +goose Up
-- Issues que se repiten: no abrir otro mientras el anterior creado por esa repetición siga abierto. Las que ya existían
-- conservan su conducta (false); las nuevas nacen activadas. skipped_* dicen la última fecha saltada y por qué issue.
-- jighub:compatible: columnas nuevas con valor por omisión; el binario anterior no las nombra.
ALTER TABLE recurring_issues
    ADD COLUMN skip_if_open boolean NOT NULL DEFAULT false,
    ADD COLUMN skipped_at timestamptz,
    ADD COLUMN skipped_number integer;
ALTER TABLE recurring_issues ALTER COLUMN skip_if_open SET DEFAULT true;

-- +goose Down
ALTER TABLE recurring_issues DROP COLUMN skip_if_open, DROP COLUMN skipped_at, DROP COLUMN skipped_number;
