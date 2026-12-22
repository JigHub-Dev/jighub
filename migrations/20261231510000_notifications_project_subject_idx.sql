-- +goose NO TRANSACTION
-- Cerrar o reescribir los avisos de un asunto, y la cascada al borrar un proyecto.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS notifications_project_subject_idx;
CREATE INDEX CONCURRENTLY notifications_project_subject_idx ON notifications (project_id, kind, subject);
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS notifications_project_subject_idx;
