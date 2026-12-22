-- +goose NO TRANSACTION
-- CountUnreadNotices, en la cabecera de cada página.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS conv_notices_unread_idx;
CREATE INDEX CONCURRENTLY conv_notices_unread_idx ON conv_notices (recipient_user_id) WHERE read_at IS NULL;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS conv_notices_unread_idx;
