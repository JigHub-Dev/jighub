-- +goose NO TRANSACTION
-- Las reversiones declaradas (`import` con of_tx): la pareja de trunk_index_revert_idx para saber qué está revertido.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS trunk_index_revert_declarado_idx;
CREATE INDEX CONCURRENTLY trunk_index_revert_declarado_idx ON trunk_index (project_id, of_tx) WHERE kind = 'import' AND of_tx IS NOT NULL;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS trunk_index_revert_declarado_idx;
