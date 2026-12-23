-- Retirar una versión publicada (internal/releases/retirar.go): se sigue pudiendo bajar, con su aviso, y deja de contar como la
-- última. Quién lo hizo queda en la auditoría.
-- jighub:compatible: columnas nuevas con valor por omisión; el binario anterior no las escribe.
-- +goose Up
ALTER TABLE releases ADD COLUMN withdrawn_at timestamptz;
ALTER TABLE releases ADD COLUMN withdrawn_reason text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE releases DROP COLUMN withdrawn_reason;
ALTER TABLE releases DROP COLUMN withdrawn_at;
