-- +goose Up
-- «Para mirar» más útil: posponer, guardar y correo inmediato por tipo.
--
-- `snoozed_until`: el aviso sale de la lista y del contador hasta esa hora, y vuelve solo (no hay trabajo que lo despierte:
-- las consultas comparan con now()). `saved_at`: el aviso guardado no se cierra con «Marcar todo como hecho».
-- Las dos columnas existen en `notifications` (avisos de jighub) y en `conv_notices` (menciones de la conversación), porque la
-- bandeja las mezcla en una sola lista. `email_off_kinds` son los tipos de los que la persona no quiere el correo inmediato.

ALTER TABLE notifications ADD COLUMN snoozed_until timestamptz;
ALTER TABLE notifications ADD COLUMN saved_at timestamptz;
CREATE INDEX notifications_snoozed_idx ON notifications (user_id, snoozed_until) WHERE snoozed_until IS NOT NULL;

ALTER TABLE conv_notices ADD COLUMN snoozed_until timestamptz;
ALTER TABLE conv_notices ADD COLUMN saved_at timestamptz;

ALTER TABLE notification_prefs ADD COLUMN email_off_kinds text[] NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE notification_prefs DROP COLUMN email_off_kinds;
ALTER TABLE conv_notices DROP COLUMN saved_at;
ALTER TABLE conv_notices DROP COLUMN snoozed_until;
DROP INDEX notifications_snoozed_idx;
ALTER TABLE notifications DROP COLUMN saved_at;
ALTER TABLE notifications DROP COLUMN snoozed_until;
