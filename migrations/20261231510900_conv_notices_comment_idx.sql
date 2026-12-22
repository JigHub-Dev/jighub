-- +goose NO TRANSACTION
-- La cascada desde conv_comments, por cada comentario borrado.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS conv_notices_comment_idx;
CREATE INDEX CONCURRENTLY conv_notices_comment_idx ON conv_notices (comment_id) WHERE comment_id IS NOT NULL;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS conv_notices_comment_idx;
