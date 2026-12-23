-- +goose Up
-- Quien sigue a una organización puede pedir aparte el aviso de sus anuncios (docs/COMUNIDAD-WEB.md). Apagado de origen:
-- seguir no avisa. Solo se usa en las filas de organización.
ALTER TABLE follows ADD COLUMN announcements boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE follows DROP COLUMN announcements;
