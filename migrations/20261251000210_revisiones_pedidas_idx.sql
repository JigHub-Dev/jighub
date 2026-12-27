-- +goose NO TRANSACTION
-- «Lo que me pidieron revisar» recorría todas las peticiones pendientes de sus proyectos. La condición es «a mi cuenta, o a mi
-- nombre si la petición no tiene cuenta», y lower() no es «leakproof»: con la seguridad por filas no llega a ningún índice.
-- Las dos ramas tienen ahora el suyo sin lower(): por cuenta, y las que no tienen cuenta por proyecto (el nombre se compara
-- sobre esas pocas).
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS review_requests_user_pending_idx;
CREATE INDEX CONCURRENTLY review_requests_user_pending_idx ON review_requests (requested_user_id, project_id)
    WHERE state = 'pending' AND requested_user_id IS NOT NULL;
DROP INDEX CONCURRENTLY IF EXISTS review_requests_unlinked_idx;
CREATE INDEX CONCURRENTLY review_requests_unlinked_idx ON review_requests (project_id)
    WHERE state = 'pending' AND requested_user_id IS NULL;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS review_requests_unlinked_idx;
DROP INDEX CONCURRENTLY IF EXISTS review_requests_user_pending_idx;
