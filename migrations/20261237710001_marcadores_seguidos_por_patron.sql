-- +goose Up
-- Seguir marcadores por patrón (entorno-*): lo último visto de cada marcador que encaja, {"nombre": @N}. NULL: aún no se miró.
ALTER TABLE release_watches ADD COLUMN seen jsonb;
