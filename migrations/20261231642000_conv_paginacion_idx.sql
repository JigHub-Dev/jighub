-- +goose NO TRANSACTION
-- Índices de la lectura paginada de conversaciones: los hilos y los eventos de un sujeto por fecha y las respuestas de un hilo.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS conv_comments_hilos_idx;
CREATE INDEX CONCURRENTLY conv_comments_hilos_idx ON conv_comments (project_id, subject_kind, subject_key, created_at, id)
    WHERE thread_id IS NULL AND role = 'comment';
DROP INDEX CONCURRENTLY IF EXISTS conv_comments_respuestas_idx;
CREATE INDEX CONCURRENTLY conv_comments_respuestas_idx ON conv_comments (thread_id, created_at, id) WHERE thread_id IS NOT NULL;
DROP INDEX CONCURRENTLY IF EXISTS conv_events_fecha_idx;
CREATE INDEX CONCURRENTLY conv_events_fecha_idx ON conv_events (project_id, subject_kind, subject_key, created_at, id);
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS conv_events_fecha_idx;
DROP INDEX CONCURRENTLY IF EXISTS conv_comments_respuestas_idx;
DROP INDEX CONCURRENTLY IF EXISTS conv_comments_hilos_idx;
