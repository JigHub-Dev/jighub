-- +goose NO TRANSACTION
-- La cascada al borrar un proyecto (el índice por agente es parcial).
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS conv_notices_project_idx;
CREATE INDEX CONCURRENTLY conv_notices_project_idx ON conv_notices (project_id);
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS conv_notices_project_idx;
