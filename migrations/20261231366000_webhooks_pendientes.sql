-- Contar las entregas pendientes de un webhook al emitir (tope de cola) sin recorrer su historial.
-- +goose Up
-- jighub:compatible: la versión anterior no cambia; las entregas se depuran a los 30 días, así que el índice se construye en segundos y mientras tanto sus escrituras esperan, no fallan.
CREATE INDEX webhook_deliveries_pending_idx ON webhook_deliveries (webhook_id, created_at) WHERE state = 'pending';

-- +goose Down
DROP INDEX webhook_deliveries_pending_idx;
