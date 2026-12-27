-- +goose NO TRANSACTION
-- El perfil busca por cuenta las revisiones que dejó, sin recorrer las de todos.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS land_reviews_reviewer_idx;
CREATE INDEX CONCURRENTLY land_reviews_reviewer_idx ON land_reviews (reviewer_id) WHERE reviewer_id IS NOT NULL;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS land_reviews_reviewer_idx;
