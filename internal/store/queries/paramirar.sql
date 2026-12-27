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
-- Uno hecho no se guarda; soltar sí vale sobre uno que se cerró solo, que sigue en «Guardados» hasta que la persona lo quita.
UPDATE notifications SET saved_at = CASE WHEN sqlc.arg(saved)::boolean THEN COALESCE(saved_at, now()) ELSE NULL END
WHERE id = $1 AND user_id = $2 AND group_key = '' AND (state <> 'hecha' OR NOT sqlc.arg(saved)::boolean);

-- name: SnoozeNotice :exec
UPDATE conv_notices SET snoozed_until = sqlc.arg(until), read_at = NULL WHERE id = $1 AND recipient_user_id = $2 AND read_at IS NULL;

-- name: WakeNotice :exec
UPDATE conv_notices SET snoozed_until = NULL WHERE id = $1 AND recipient_user_id = $2;

-- name: MarkNoticeUnread :exec
UPDATE conv_notices SET read_at = NULL WHERE id = $1 AND recipient_user_id = $2;

-- name: SaveNotice :exec
UPDATE conv_notices SET saved_at = CASE WHEN sqlc.arg(saved)::boolean THEN COALESCE(saved_at, now()) ELSE NULL END
WHERE id = $1 AND recipient_user_id = $2 AND (read_at IS NULL OR NOT sqlc.arg(saved)::boolean);

-- Una mención propia, para marcarla por la API; con la misma condición de sección encendida que la lista.
-- name: GetNotice :one
SELECT * FROM conv_notices WHERE id = $1 AND recipient_user_id = $2 AND jighub_asunto_abierto(project_id, subject_kind);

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

-- «Guardados» (internal/web/paramirar_guardados.go): sin el recorte de la lista, para que uno antiguo no desaparezca. Las
-- columnas son las de ListInbox y ListNoticesForUser. Entra todo lo que lleva `saved_at`, también lo que se cerró solo.

-- name: ListSavedInbox :many
SELECT n.id, n.user_id, n.project_id, n.event_id, n.kind, n.urgency, n.group_key, n.subject, n.title,
       (CASE WHEN EXISTS (SELECT 1 FROM (SELECT (CASE WHEN n.href ~ '#c-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' THEN right(n.href, 36)::uuid END) AS cid OFFSET 0) k JOIN conv_comments c ON c.id = k.cid
                          WHERE (c.deleted_at IS NOT NULL OR c.edited_at > n.created_at OR EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
                                 OR EXISTS (SELECT 1 FROM discussions dh WHERE dh.project_id = c.project_id AND c.subject_kind = 'discussion' AND dh.number::text = c.subject_key AND dh.hidden)))
             THEN '' ELSE n.body END)::text AS body,
       n.href, n.tx, n.count, n.detail, n.state, n.created_at, n.updated_at, n.seen_at, n.done_at, n.emailed_at, n.snoozed_until, n.saved_at, p.slug AS project_slug, p.name AS project_name, o.slug AS org_slug FROM notifications n
LEFT JOIN projects p ON p.id = n.project_id
LEFT JOIN organizations o ON o.id = p.org_id
WHERE n.user_id = $1 AND n.saved_at IS NOT NULL AND NOT COALESCE((p.issues_off AND n.href ~ '^/[^/]+/[^/]+/(issues|hitos|preguntas|filtros)([/?#]|$)')
       OR (p.wiki_off AND n.href ~ '^/[^/]+/[^/]+/wiki([/?#]|$)') OR (NOT p.discussions_on AND n.href ~ '^/[^/]+/[^/]+/discusiones([/?#]|$)'), false);

-- name: ListSavedNotices :many
SELECT n.id, n.recipient_user_id, n.recipient_agent, n.project_id, n.kind, n.subject_kind, n.subject_key, n.comment_id, n.from_name,
       (CASE WHEN EXISTS (SELECT 1 FROM conv_comments c WHERE c.id = n.comment_id AND (c.deleted_at IS NOT NULL OR c.edited_at > n.created_at))
               OR EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = n.comment_id AND h.kind = 'hidden')
               OR EXISTS (SELECT 1 FROM discussions dh WHERE dh.project_id = n.project_id AND n.subject_kind = 'discussion' AND dh.number::text = n.subject_key AND dh.hidden)
             THEN '' ELSE n.excerpt END)::text AS excerpt,
       n.created_at, n.read_at, n.snoozed_until, n.saved_at, n.request_id, n.mail_pending,
       p.slug AS project_slug, p.name AS project_name, o.slug AS org_slug
FROM conv_notices n JOIN projects p ON p.id = n.project_id JOIN organizations o ON o.id = p.org_id
WHERE n.recipient_user_id = $1 AND n.saved_at IS NOT NULL AND NOT ((p.issues_off AND n.subject_kind = 'issue') OR (p.wiki_off AND n.subject_kind = 'wiki') OR (NOT p.discussions_on AND n.subject_kind = 'discussion'));

-- name: HeldRevertNoticeExists :one
-- ¿Ya se le avisó de esta reversión retenida? Cuenta también lo que dio por hecho.
SELECT EXISTS (SELECT 1 FROM notifications WHERE user_id = $1 AND project_id = $2 AND kind = $3 AND subject = $4);

-- name: ResolveHeldRevertNotices :exec
-- Cierra los avisos de reversiones retenidas que ya no esperan a nadie; los de las reversiones hechas no se tocan.
UPDATE notifications SET state = 'hecha', done_at = now()
WHERE project_id = sqlc.arg(project_id) AND kind = sqlc.arg(kind) AND state <> 'hecha' AND starts_with(subject, 'retenida ')
  AND NOT (subject = ANY(sqlc.arg(subjects)::text[]));

-- name: DiscussionTitles :many
-- Los títulos que se pueden pintar de las discusiones que nombran unos avisos, pedidas por pares proyecto y número.
SELECT d.project_id, d.number, d.title
FROM discussions d
JOIN (SELECT unnest(sqlc.arg(projects)::uuid[]) AS project_id, unnest(sqlc.arg(numbers)::int[]) AS number) asked
    ON asked.project_id = d.project_id AND asked.number = d.number
WHERE NOT d.hidden
GROUP BY d.project_id, d.number, d.title;
