-- +goose NO TRANSACTION
-- La lista de issues con filtros, en el orden por defecto (los más nuevos), sale del índice en vez de ordenar todos.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS issues_recent_idx;
CREATE INDEX CONCURRENTLY issues_recent_idx ON issues (project_id, state, created_at DESC, id);
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS issues_recent_idx;
