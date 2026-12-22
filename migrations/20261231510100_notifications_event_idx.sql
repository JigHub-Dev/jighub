-- +goose NO TRANSACTION
-- La clave foránea a events (SET NULL) y PurgeJigNoticesSince.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS notifications_event_idx;
CREATE INDEX CONCURRENTLY notifications_event_idx ON notifications (event_id) WHERE event_id IS NOT NULL;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS notifications_event_idx;
