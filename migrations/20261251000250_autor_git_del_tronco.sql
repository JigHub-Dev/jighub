-- +goose Up
-- El autor de la confirmación de git de un cambio subido desde git: el historial lo enseña en vez del agente que lo subió. Lo
-- escribe el índice; lo indexado antes se queda vacío y se enseña como hasta ahora.
ALTER TABLE trunk_index ADD COLUMN git_author text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE trunk_index DROP COLUMN git_author;
