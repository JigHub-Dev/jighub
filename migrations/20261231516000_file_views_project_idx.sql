-- +goose NO TRANSACTION
-- La cascada al borrar un proyecto (la clave empieza por user_id).
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS file_views_project_idx;
CREATE INDEX CONCURRENTLY file_views_project_idx ON file_views (project_id);
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS file_views_project_idx;
