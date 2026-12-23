-- «Recordármelo»: un aviso propio, pospuesto hasta la hora elegida (internal/recordatorios). Vuelve y se cierra como cualquier
-- aviso de «Para mirar»; updated_at es la hora elegida para que al volver quede arriba y aún pueda salir por correo.

-- name: DeletePendingReminder :execrows
DELETE FROM notifications
WHERE user_id = sqlc.arg(user_id) AND project_id = sqlc.arg(project_id)::uuid AND kind = 'recordatorio'
  AND subject = sqlc.arg(subject) AND state <> 'hecha';

-- name: InsertReminder :exec
INSERT INTO notifications (user_id, project_id, kind, urgency, subject, title, href, detail, snoozed_until, updated_at)
VALUES (sqlc.arg(user_id), sqlc.arg(project_id)::uuid, 'recordatorio', 'inmediata', sqlc.arg(subject), sqlc.arg(title), sqlc.arg(href),
        '{"correo":"respuesta"}', sqlc.arg(at)::timestamptz, sqlc.arg(at)::timestamptz);

-- name: GetPendingReminder :one
SELECT snoozed_until::timestamptz AS at FROM notifications
WHERE user_id = sqlc.arg(user_id) AND project_id = sqlc.arg(project_id)::uuid AND kind = 'recordatorio'
  AND subject = sqlc.arg(subject) AND state <> 'hecha' AND snoozed_until > now()
ORDER BY snoozed_until LIMIT 1;
