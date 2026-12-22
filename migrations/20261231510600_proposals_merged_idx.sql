-- +goose NO TRANSACTION
-- La vista change_authors busca la propuesta de cada @N.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS proposals_merged_idx;
CREATE INDEX CONCURRENTLY proposals_merged_idx ON proposals (project_id, merged_tx) WHERE merged_tx IS NOT NULL;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS proposals_merged_idx;
