-- +goose NO TRANSACTION
-- La clave foránea closed_by_project_id al borrar un proyecto.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS issues_closed_by_project_idx;
CREATE INDEX CONCURRENTLY issues_closed_by_project_idx ON issues (closed_by_project_id) WHERE closed_by_project_id IS NOT NULL;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS issues_closed_by_project_idx;
