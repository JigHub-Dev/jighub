-- Acciones de «Para mirar» sobre los avisos de jighub (`notifications`) y las menciones de la conversación (`conv_notices`).

-- name: SnoozeNotification :exec
-- Pospone: sale de la lista y del contador hasta `until`, y vuelve como nueva.
UPDATE notifications SET snoozed_until = sqlc.arg(until), state = 'nueva', seen_at = NULL
WHERE id = $1 AND user_id = $2 AND state <> 'hecha' AND group_key = '';

-- name: WakeNotification :exec
UPDATE notifications SET snoozed_until = NULL WHERE id = $1 AND user_id = $2;

-- name: MarkNotificationUnread :exec
-- Vuelve a «nueva» un aviso visto o cerrado. Los resúmenes por tarea no se reabren (tienen una sola fila abierta por grupo).
UPDATE notifications SET state = 'nueva', seen_at = NULL, done_at = NULL WHERE id = $1 AND user_id = $2 AND group_key = '';

-- name: SaveNotification :exec
UPDATE notifications SET saved_at = CASE WHEN sqlc.arg(saved)::boolean THEN COALESCE(saved_at, now()) ELSE NULL END
WHERE id = $1 AND user_id = $2 AND state <> 'hecha' AND group_key = '';

-- name: SnoozeNotice :exec
UPDATE conv_notices SET snoozed_until = sqlc.arg(until), read_at = NULL WHERE id = $1 AND recipient_user_id = $2 AND read_at IS NULL;

-- name: WakeNotice :exec
UPDATE conv_notices SET snoozed_until = NULL WHERE id = $1 AND recipient_user_id = $2;

-- name: MarkNoticeUnread :exec
UPDATE conv_notices SET read_at = NULL WHERE id = $1 AND recipient_user_id = $2;

-- name: SaveNotice :exec
UPDATE conv_notices SET saved_at = CASE WHEN sqlc.arg(saved)::boolean THEN COALESCE(saved_at, now()) ELSE NULL END
WHERE id = $1 AND recipient_user_id = $2 AND read_at IS NULL;

-- name: MarkNoticeRead :exec
UPDATE conv_notices SET read_at = now(), saved_at = NULL, snoozed_until = NULL WHERE id = $1 AND recipient_user_id = $2 AND read_at IS NULL;

-- name: MarkNoticesReadByIDs :exec
-- Varias menciones de la lista; lo guardado y lo pospuesto no se cierra.
UPDATE conv_notices SET read_at = now()
WHERE recipient_user_id = $1 AND id = ANY(sqlc.arg(ids)::uuid[]) AND read_at IS NULL AND saved_at IS NULL
  AND (snoozed_until IS NULL OR snoozed_until <= now());

-- name: ResolveNotificationsExcept :exec
-- Cierra los avisos abiertos de un tipo cuyo asunto ya no está en la lista (tras un reinicio, el Watcher no recuerda cuáles abrió).
UPDATE notifications SET state = 'hecha', done_at = now()
WHERE project_id = $1 AND kind = $2 AND state <> 'hecha' AND NOT (subject = ANY(sqlc.arg(subjects)::text[]));
