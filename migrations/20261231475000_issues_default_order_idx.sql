-- +goose NO TRANSACTION
-- La lista de issues sin filtros (fijados arriba y luego los más nuevos) sale del índice en vez de ordenar todos.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS issues_default_idx;
CREATE INDEX CONCURRENTLY issues_default_idx ON issues (project_id, state, ((pinned_at IS NULL)), pinned_at DESC, created_at DESC, id);
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS issues_default_idx;
