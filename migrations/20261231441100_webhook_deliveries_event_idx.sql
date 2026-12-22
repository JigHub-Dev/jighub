-- +goose NO TRANSACTION
-- Saber si un webhook ya tiene la entrega de un evento antes de crearla (registro repetido tras un fallo).
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS webhook_deliveries_event_idx;
CREATE INDEX CONCURRENTLY webhook_deliveries_event_idx ON webhook_deliveries (event_id, webhook_id);
-- El barrido de huérfanos solo mira las pendientes.
DROP INDEX CONCURRENTLY IF EXISTS webhook_deliveries_pending_age_idx;
CREATE INDEX CONCURRENTLY webhook_deliveries_pending_age_idx ON webhook_deliveries (created_at) WHERE state = 'pending';
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS webhook_deliveries_event_idx;
DROP INDEX CONCURRENTLY IF EXISTS webhook_deliveries_pending_age_idx;
