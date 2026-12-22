-- +goose NO TRANSACTION
-- ListInbox en su mismo orden: un LIMIT no ordena todos los avisos de la persona.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS notifications_inbox_idx;
CREATE INDEX CONCURRENTLY notifications_inbox_idx ON notifications (user_id, ((state = 'hecha')), updated_at DESC);
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS notifications_inbox_idx;
