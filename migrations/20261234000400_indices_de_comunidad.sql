-- +goose NO TRANSACTION
-- Las listas de comunidad que se piden sin sesión y ordenan por fecha: los cambios de la wiki, el feed de discusiones de un
-- proyecto y lo que abrió una cuenta (su perfil y su feed). Sin estos índices se ordena todo lo del proyecto, o se recorre la
-- tabla entera, en cada visita.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS wiki_revisions_recent_idx;
CREATE INDEX CONCURRENTLY wiki_revisions_recent_idx ON wiki_revisions (project_id, created_at DESC);
DROP INDEX CONCURRENTLY IF EXISTS discussions_new_idx;
CREATE INDEX CONCURRENTLY discussions_new_idx ON discussions (project_id, created_at DESC);
DROP INDEX CONCURRENTLY IF EXISTS discussions_author_idx;
CREATE INDEX CONCURRENTLY discussions_author_idx ON discussions (author_id, created_at DESC) WHERE author_id IS NOT NULL;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS wiki_revisions_recent_idx;
DROP INDEX CONCURRENTLY IF EXISTS discussions_new_idx;
DROP INDEX CONCURRENTLY IF EXISTS discussions_author_idx;
