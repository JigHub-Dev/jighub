-- +goose NO TRANSACTION
-- La clave foránea source_project_id (SET NULL) al borrar un proyecto.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS proposals_source_idx;
CREATE INDEX CONCURRENTLY proposals_source_idx ON proposals (source_project_id) WHERE source_project_id IS NOT NULL;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS proposals_source_idx;
