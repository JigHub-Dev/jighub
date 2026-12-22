-- +goose NO TRANSACTION
-- ListPendingSecurityEmail: solo los avisos de seguridad sin enviar.
-- Sin plazo de bloqueo: CONCURRENTLY espera a las transacciones abiertas sin parar las escrituras. El DROP quita el resto
-- inválido de un intento cortado.
-- +goose Up
SET lock_timeout = 0;
DROP INDEX CONCURRENTLY IF EXISTS notifications_mail_security_idx;
CREATE INDEX CONCURRENTLY notifications_mail_security_idx ON notifications (user_id, created_at) WHERE emailed_at IS NULL AND kind = 'seguridad';
SET lock_timeout = '5s';

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS notifications_mail_security_idx;
