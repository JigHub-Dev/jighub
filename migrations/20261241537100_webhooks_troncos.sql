-- +goose Up
-- Filtro opcional por tronco en los webhooks: vacío recibe todo; con nombres o patrones, lo que pasa en un tronco solo si
-- es alguno de ellos (internal/webhooks/troncos_filtro.go).

ALTER TABLE webhooks ADD COLUMN trunks text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE webhooks DROP COLUMN trunks;
