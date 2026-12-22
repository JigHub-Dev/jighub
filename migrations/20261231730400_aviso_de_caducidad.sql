-- +goose Up
-- El aviso de credenciales que caducan tiene su propio interruptor de correo (docs/diseno/aviso-de-caducidad.md): quien ya se
-- había dado de baja de todo lo dirigido a su persona tampoco lo recibe.
UPDATE notification_prefs SET email_off_kinds = array_append(email_off_kinds, 'caducidad')
 WHERE email_off_kinds @> ARRAY['mencion', 'respuesta', 'revision', 'union', 'invitacion']::text[] AND NOT ('caducidad' = ANY(email_off_kinds));

-- +goose Down
UPDATE notification_prefs SET email_off_kinds = array_remove(email_off_kinds, 'caducidad');
