-- +goose Up
-- El correo de avisos solo cuenta lo que pasa desde que se actualiza (docs/NOTIFICACIONES.md, «Correo»). Nada se borra: lo
-- anterior sigue en la web.
SELECT set_config('jighub.bypass', 'on', true);

-- Lo guardado sin enviar se da por tratado: esta versión escribe también a la dirección de la cuenta, y la anterior no. De
-- seguridad se deja la última hora, que la anterior todavía estaba por enviar.
UPDATE notifications SET emailed_at = now()
WHERE emailed_at IS NULL AND (kind <> 'seguridad' OR created_at < now() - interval '1 hour');

-- Un resumen de tarea abierto vuelve a salir con cada land: se anota lo que ya llevaba para que el correo no lo cuente.
UPDATE notifications
SET detail = detail || jsonb_build_object('antes', COALESCE((detail->>'lands')::int, 0), 'antes_revertidos', COALESCE((detail->>'revertidos')::int, 0))
WHERE kind = 'resumen-tarea' AND state <> 'hecha';

-- Desde cuándo cuenta: el resumen semanal mira siete días atrás (ListPendingEmail). En una instalación nueva no hace falta.
INSERT INTO instance_settings (key, value)
SELECT 'correo_desde', now()::text WHERE EXISTS (SELECT 1 FROM users)
ON CONFLICT (key) DO NOTHING;

-- +goose Down
DELETE FROM instance_settings WHERE key = 'correo_desde';
