-- +goose NO TRANSACTION
-- «Lo mío desde mi último cursor» (GET /api/v1/user/events) lee los avisos de una cuenta en el orden en que cambiaron. Las
-- menciones ya tienen su índice (conv_notices_user_idx).
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS notifications_user_changed_idx;
CREATE INDEX CONCURRENTLY notifications_user_changed_idx ON notifications (user_id, updated_at, id);
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS notifications_user_changed_idx;
