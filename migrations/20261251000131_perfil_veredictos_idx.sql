-- +goose NO TRANSACTION
-- Lo mismo con los veredictos de propuestas.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS proposal_verdicts_reviewer_idx;
CREATE INDEX CONCURRENTLY proposal_verdicts_reviewer_idx ON proposal_verdicts (reviewer_id, project_id);
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS proposal_verdicts_reviewer_idx;
