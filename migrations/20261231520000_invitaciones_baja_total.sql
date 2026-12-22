-- +goose Up
-- Las invitaciones pasan a tener su propio interruptor de correo: quien ya se había dado de baja de todo lo dirigido a su persona
-- tampoco las recibe.
UPDATE notification_prefs SET email_off_kinds = array_append(email_off_kinds, 'invitacion')
 WHERE email_off_kinds @> ARRAY['mencion', 'respuesta', 'revision', 'union']::text[] AND NOT ('invitacion' = ANY(email_off_kinds));

-- +goose Down
UPDATE notification_prefs SET email_off_kinds = array_remove(email_off_kinds, 'invitacion');
