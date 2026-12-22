-- +goose Up
-- Correo de lo que va dirigido a una persona (docs/NOTIFICACIONES.md, «Correo»).
-- Las menciones, respuestas y revisiones de la conversación salen por correo. `mail_pending` nace en falso: lo que ya estaba
-- antes de esta versión, y lo que escriba la anterior mientras se actualiza, no se envía.
ALTER TABLE conv_notices ADD COLUMN mail_pending boolean NOT NULL DEFAULT false;
CREATE INDEX conv_notices_mail_idx ON conv_notices (created_at) WHERE mail_pending;

-- Cuándo salió el último correo de avisos de cada persona: entre uno y otro pasa al menos la ventana de agrupado.
ALTER TABLE notification_prefs ADD COLUMN last_notice_at timestamptz;

-- «revisó sin reparos» es un aviso nuevo para quien responde por el cambio.
-- jighub:compatible: la lista nueva contiene la anterior entera; la versión anterior sigue escribiendo los suyos
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
-- jighub:compatible: la lista nueva contiene la anterior entera
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked', 'review_request', 'review_ok'));

-- +goose Down
DELETE FROM conv_notices WHERE kind = 'review_ok';
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check
    CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened', 'unblocked', 'review_request'));
ALTER TABLE notification_prefs DROP COLUMN last_notice_at;
DROP INDEX conv_notices_mail_idx;
ALTER TABLE conv_notices DROP COLUMN mail_pending;
