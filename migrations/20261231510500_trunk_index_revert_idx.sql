-- +goose NO TRANSACTION
-- «¿Se revirtió este cambio?» (tarjetas, autoría y perfiles).
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS trunk_index_revert_idx;
CREATE INDEX CONCURRENTLY trunk_index_revert_idx ON trunk_index (project_id, of_tx) WHERE kind = 'revert';
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS trunk_index_revert_idx;
