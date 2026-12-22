-- +goose Up
-- La autoría ahora sigue a un archivo por sus renombres (`blame` con follow_renames): lo guardado antes empezaba de cero en cada renombre.
DELETE FROM blame_cache;
-- Rutas por las que pasó el archivo antes del nombre actual (de la más reciente a la más vieja).
ALTER TABLE blame_cache ADD COLUMN renamed_from text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE blame_cache DROP COLUMN renamed_from;
