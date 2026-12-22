-- El reparto de un evento ya guardado (internal/notify/reparto.go).

-- name: GetHubEvent :one
SELECT * FROM events WHERE id = $1;

-- name: LockHubEvent :one
-- Mientras se le deja el aviso a alguien, nadie cierra el asunto a medias (SettleHubEvents espera a que termine).
SELECT id FROM events WHERE id = $1 FOR SHARE;

-- name: MarkHubEvent :execrows
INSERT INTO event_marks (event_id, mark) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: HubEventMarked :one
SELECT EXISTS (SELECT 1 FROM event_marks WHERE event_id = $1 AND mark = $2);

-- name: SettleHubEvents :exec
-- El asunto se cerró: lo que aún no se repartió de él ya no abre avisos.
INSERT INTO event_marks (event_id, mark)
SELECT e.id, 'cerrado' FROM events e
WHERE e.project_id = sqlc.arg(project_id)::uuid AND e.kind = sqlc.arg(kind)::text AND e.subject = sqlc.arg(subject)::text
  AND e.id < sqlc.arg(before)::bigint
ORDER BY e.id
FOR UPDATE
ON CONFLICT DO NOTHING;

-- name: SettleHubEventsExcept :exec
-- Lo mismo para todo lo que no está en `subjects`. Una semana basta: ningún reparto que se reintente dura más.
INSERT INTO event_marks (event_id, mark)
SELECT e.id, 'cerrado' FROM events e
WHERE e.project_id = sqlc.arg(project_id)::uuid AND e.kind = sqlc.arg(kind)::text AND NOT (e.subject = ANY(sqlc.arg(subjects)::text[]))
  AND e.created_at > now() - interval '7 days'
ORDER BY e.id
FOR UPDATE
ON CONFLICT DO NOTHING;

-- name: ResolveNotificationsBefore :exec
-- Cierra los avisos de un asunto que vienen de eventos anteriores a `before`: un reintento no cierra los de uno posterior.
UPDATE notifications SET state = 'hecha', done_at = now()
WHERE project_id = sqlc.arg(project_id)::uuid AND kind = sqlc.arg(kind)::text AND subject = sqlc.arg(subject)::text AND state <> 'hecha'
  AND (event_id IS NULL OR event_id < sqlc.arg(before)::bigint);

-- name: RetitleHubEvents :exec
UPDATE events SET title = sqlc.arg(title)::text, body = sqlc.arg(body)::text
WHERE project_id = sqlc.arg(project_id)::uuid AND kind = sqlc.arg(kind)::text AND subject = sqlc.arg(subject)::text
  AND NOT EXISTS (SELECT 1 FROM event_marks m WHERE m.event_id = events.id AND m.mark = 'eventos');

-- name: LockNotices :exec
-- Un reparto a la vez por persona: el resumen de tarea se lee y se reescribe, y el aviso que se suma no se abre dos veces.
SELECT pg_advisory_xact_lock(hashtextextended('aviso:' || sqlc.arg(user_id)::text, 0));

-- name: HasReviewNotice :one
-- El reparo que se dejó desde jighub ya avisó en la conversación a esta persona.
SELECT EXISTS (SELECT 1 FROM conv_notices
    WHERE recipient_user_id = sqlc.arg(user_id)::uuid AND project_id = sqlc.arg(project_id)::uuid AND kind = 'review'
      AND subject_kind = 'land' AND subject_key = sqlc.arg(tx)::text AND from_name = sqlc.arg(author)::text
      AND created_at > now() - interval '1 day');

-- name: DeliveryExists :one
SELECT EXISTS (SELECT 1 FROM webhook_deliveries
    WHERE webhook_id = sqlc.arg(webhook_id)::uuid AND event_id = sqlc.arg(event_id)::uuid AND redelivery_of IS NULL);
