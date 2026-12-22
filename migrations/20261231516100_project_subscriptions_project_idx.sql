-- +goose NO TRANSACTION
-- La cascada al borrar un proyecto y ListSubscriptions (el índice que había es solo de las explícitas).
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS project_subscriptions_project_idx;
CREATE INDEX CONCURRENTLY project_subscriptions_project_idx ON project_subscriptions (project_id);
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS project_subscriptions_project_idx;
