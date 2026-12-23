-- +goose NO TRANSACTION
-- «Guardados» de «Para mirar» se lee en cada carga de la bandeja: que no recorra todos los avisos de la persona.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS notifications_saved_idx;
CREATE INDEX CONCURRENTLY notifications_saved_idx ON notifications (user_id) WHERE saved_at IS NOT NULL;
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS notifications_saved_idx;
