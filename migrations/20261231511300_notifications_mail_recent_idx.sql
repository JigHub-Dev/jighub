-- +goose NO TRANSACTION
-- ListPendingEmail: los tres últimos días, del más antiguo al más nuevo, sin recorrer lo que ya no sale.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS notifications_mail_recent_idx;
CREATE INDEX CONCURRENTLY notifications_mail_recent_idx ON notifications (updated_at, id) WHERE emailed_at IS NULL AND state <> 'hecha' AND kind <> 'seguridad';
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS notifications_mail_recent_idx;
