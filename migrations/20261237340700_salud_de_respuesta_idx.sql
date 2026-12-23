-- +goose NO TRANSACTION
-- La salud de respuesta del resumen de un periodo mira lo abierto y lo escrito entre dos fechas, y si una cuenta ya había
-- abierto algo antes. Sin estos índices recorre todo lo del proyecto en cada visita.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS conv_comments_recent_idx;
CREATE INDEX CONCURRENTLY conv_comments_recent_idx ON conv_comments (project_id, created_at) WHERE role = 'comment';
DROP INDEX CONCURRENTLY IF EXISTS issues_created_idx;
CREATE INDEX CONCURRENTLY issues_created_idx ON issues (project_id, created_at DESC);
DROP INDEX CONCURRENTLY IF EXISTS issues_author_id_idx;
CREATE INDEX CONCURRENTLY issues_author_id_idx ON issues (author_id, project_id, created_at) WHERE author_id IS NOT NULL;
DROP INDEX CONCURRENTLY IF EXISTS proposals_created_idx;
CREATE INDEX CONCURRENTLY proposals_created_idx ON proposals (project_id, created_at DESC);
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS conv_comments_recent_idx;
DROP INDEX CONCURRENTLY IF EXISTS issues_created_idx;
DROP INDEX CONCURRENTLY IF EXISTS issues_author_id_idx;
DROP INDEX CONCURRENTLY IF EXISTS proposals_created_idx;
