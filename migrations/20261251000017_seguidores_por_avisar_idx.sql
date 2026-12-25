-- +goose NO TRANSACTION
-- Los comentarios con seguidores por avisar, sin parar las escrituras (CONCURRENTLY; el DROP quita un intento cortado).
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS conv_comments_por_avisar_idx;
CREATE INDEX CONCURRENTLY conv_comments_por_avisar_idx ON conv_comments (created_at) WHERE follow_after IS NOT NULL;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS conv_comments_por_avisar_idx;
