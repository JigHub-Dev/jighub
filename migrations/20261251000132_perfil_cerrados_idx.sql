-- +goose NO TRANSACTION
-- Lo mismo con los issues que cerró como resueltos.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS issues_closed_by_idx;
CREATE INDEX CONCURRENTLY issues_closed_by_idx ON issues (closed_by) WHERE state = 'closed' AND close_reason = 'resolved' AND closed_by_tx IS NULL;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS issues_closed_by_idx;
