-- +goose Up
-- El correo de lo dirigido a la persona nace encendido desde esta versión. Lo que ya estaba guardado de quien no tenía el
-- correo inmediato se da por tratado: sigue en la web y no sale de golpe al actualizar.
UPDATE notifications n SET emailed_at = now()
WHERE n.emailed_at IS NULL AND n.kind IN ('mencion', 'decision', 'reparo')
  AND NOT EXISTS (SELECT 1 FROM notification_prefs pr WHERE pr.user_id = n.user_id AND pr.email_immediate);

-- +goose Down
-- Nada que deshacer: solo evita un envío.
SELECT 1;
