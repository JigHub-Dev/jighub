-- +goose Up
-- Filtro opcional por ruta en los webhooks: vacío recibe todo; con rutas o patrones, los avisos de cambios del tronco solo
-- si el cambio toca alguno (internal/webhooks/rutas.go).

ALTER TABLE webhooks ADD COLUMN paths text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE webhooks DROP COLUMN paths;
