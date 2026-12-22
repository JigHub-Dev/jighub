-- +goose NO TRANSACTION
-- jighub:compatible: columna nueva sin valor y su índice; una versión anterior no la lee ni la escribe.
-- El issue del que salió una discusión (docs/COMUNIDAD-WEB.md). El índice único impide dos discusiones del mismo issue aunque
-- haya varias réplicas. Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras.
-- +goose Up
ALTER TABLE discussions ADD COLUMN IF NOT EXISTS from_issue integer;
SET lock_timeout = 0;
-- jighub:compatible: índice de la columna nueva, que la versión anterior no escribe; se borra por si quedó a medias.
DROP INDEX CONCURRENTLY IF EXISTS discussions_from_issue_key;
-- jighub:compatible: índice de la columna nueva, que la versión anterior no escribe.
CREATE UNIQUE INDEX CONCURRENTLY discussions_from_issue_key ON discussions (project_id, from_issue) WHERE from_issue IS NOT NULL;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS discussions_from_issue_key;
ALTER TABLE discussions DROP COLUMN from_issue;
