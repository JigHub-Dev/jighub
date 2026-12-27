-- «Lo mío desde mi último cursor» (GET /api/v1/user/events): los avisos y las menciones de una cuenta en el orden en que
-- cambiaron, del más viejo al más nuevo. Marcar un aviso no mueve su fecha: solo vuelve a salir si trae algo nuevo. `until`
-- deja fuera lo de los últimos segundos, que puede tener delante una fila todavía sin confirmar. Las mismas columnas y las
-- mismas reglas de texto que la bandeja (ListInbox y ListNoticesForUser).

-- name: MyEventsNow :one
SELECT now()::timestamptz;

-- name: ListNotificationsSince :many
SELECT n.id, n.project_id, n.kind, n.urgency, n.title,
       (CASE WHEN EXISTS (SELECT 1 FROM (SELECT (CASE WHEN n.href ~ '#c-[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$' THEN right(n.href, 36)::uuid END) AS cid OFFSET 0) k JOIN conv_comments c ON c.id = k.cid
                          WHERE (c.deleted_at IS NOT NULL OR c.edited_at > n.created_at OR EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
                                 OR EXISTS (SELECT 1 FROM discussions dh WHERE dh.project_id = c.project_id AND c.subject_kind = 'discussion' AND dh.number::text = c.subject_key AND dh.hidden)))
             THEN '' ELSE n.body END)::text AS body,
       n.href, n.tx, n.count, n.detail, n.state, n.updated_at, n.snoozed_until, n.saved_at, p.slug AS project_slug, o.slug AS org_slug
FROM notifications n
LEFT JOIN projects p ON p.id = n.project_id
LEFT JOIN organizations o ON o.id = p.org_id
WHERE n.user_id = sqlc.arg(user_id)
  AND (n.updated_at > sqlc.arg(since)::timestamptz OR (n.updated_at = sqlc.arg(since)::timestamptz AND n.id > sqlc.arg(after_id)::bigint))
  AND n.updated_at <= sqlc.arg(until)::timestamptz
  AND NOT COALESCE((p.issues_off AND n.href ~ '^/[^/]+/[^/]+/(issues|hitos|preguntas|filtros)([/?#]|$)')
       OR (p.wiki_off AND n.href ~ '^/[^/]+/[^/]+/wiki([/?#]|$)') OR (NOT p.discussions_on AND n.href ~ '^/[^/]+/[^/]+/discusiones([/?#]|$)'), false)
ORDER BY n.updated_at, n.id
LIMIT sqlc.arg(max_rows);

-- name: ListNoticesSince :many
SELECT n.id, n.recipient_user_id, n.recipient_agent, n.project_id, n.kind, n.subject_kind, n.subject_key, n.comment_id, n.from_name,
       (CASE WHEN EXISTS (SELECT 1 FROM conv_comments c WHERE c.id = n.comment_id AND (c.deleted_at IS NOT NULL OR c.edited_at > n.created_at))
               OR EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = n.comment_id AND h.kind = 'hidden')
               OR EXISTS (SELECT 1 FROM discussions dh WHERE dh.project_id = n.project_id AND n.subject_kind = 'discussion' AND dh.number::text = n.subject_key AND dh.hidden)
             THEN '' ELSE n.excerpt END)::text AS excerpt,
       n.created_at, n.read_at, n.snoozed_until, n.saved_at, n.request_id, n.mail_pending,
       p.slug AS project_slug, p.name AS project_name, o.slug AS org_slug
FROM conv_notices n JOIN projects p ON p.id = n.project_id JOIN organizations o ON o.id = p.org_id
WHERE n.recipient_user_id = sqlc.arg(user_id)::uuid
  AND (n.created_at > sqlc.arg(since)::timestamptz OR (n.created_at = sqlc.arg(since)::timestamptz AND n.id > sqlc.arg(after_id)::uuid))
  AND n.created_at <= sqlc.arg(until)::timestamptz
  AND NOT ((p.issues_off AND n.subject_kind = 'issue') OR (p.wiki_off AND n.subject_kind = 'wiki') OR (NOT p.discussions_on AND n.subject_kind = 'discussion'))
ORDER BY n.created_at, n.id
LIMIT sqlc.arg(max_rows);
