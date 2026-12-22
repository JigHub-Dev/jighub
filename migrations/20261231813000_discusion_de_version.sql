-- +goose NO TRANSACTION
-- La versión que anuncia una discusión (docs/COMUNIDAD-WEB.md). El índice único impide dos discusiones de la misma versión
-- aunque haya varias réplicas. Sin plazo de bloqueo para el índice: CONCURRENTLY espera sin parar las escrituras.
-- +goose Up
-- jighub:compatible: columna nueva sin valor; una versión anterior no la lee ni la escribe.
ALTER TABLE discussions ADD COLUMN IF NOT EXISTS release_id uuid;
-- jighub:compatible: repetir la migración a medias; la restricción es de la columna nueva.
ALTER TABLE discussions DROP CONSTRAINT IF EXISTS discussions_release_fk;
-- jighub:compatible: sobre la columna nueva, que la versión anterior no escribe; NOT VALID no recorre la tabla.
ALTER TABLE discussions ADD CONSTRAINT discussions_release_fk FOREIGN KEY (release_id) REFERENCES releases (id) ON DELETE SET NULL NOT VALID;
ALTER TABLE discussions VALIDATE CONSTRAINT discussions_release_fk;
SET lock_timeout = 0;
-- jighub:compatible: índice de la columna nueva, que la versión anterior no escribe; se borra por si quedó a medias.
DROP INDEX CONCURRENTLY IF EXISTS discussions_release_key;
-- jighub:compatible: índice de la columna nueva, que la versión anterior no escribe.
CREATE UNIQUE INDEX CONCURRENTLY discussions_release_key ON discussions (release_id) WHERE release_id IS NOT NULL;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS discussions_release_key;
ALTER TABLE discussions DROP COLUMN release_id;
