-- +goose Up
-- El aviso de una función puede decir quién la usa (internal/pathwatch, docs/diseno/AVISOS-DE-CODIGO.md). Solo se añade.
ALTER TABLE code_watches ADD COLUMN with_users boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE code_watches DROP COLUMN with_users;
