-- +goose NO TRANSACTION
-- Las cifras por ventana de las tarjetas de proyecto (community cardSelect).
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS trunk_index_landed_idx;
CREATE INDEX CONCURRENTLY trunk_index_landed_idx ON trunk_index (project_id, landed_at);
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS trunk_index_landed_idx;
