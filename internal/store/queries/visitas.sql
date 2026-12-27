-- Lo nuevo de una conversación desde la última visita (internal/visitas).

-- name: TouchConvVisit :one
INSERT INTO conversation_visits (user_id, project_id, subject_kind, subject_key) VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, project_id, subject_kind, subject_key) DO UPDATE SET
    since = CASE WHEN conversation_visits.seen_at < now() - interval '30 minutes' THEN conversation_visits.seen_at ELSE conversation_visits.since END,
    seen_at = now()
RETURNING since;

-- Lo que devolvería TouchConvVisit, sin escribir: para una página que se prepara antes de que nadie la abra.
-- name: NextConvVisit :one
SELECT COALESCE((SELECT CASE WHEN v.seen_at < now() - interval '30 minutes' THEN v.seen_at ELSE v.since END
    FROM conversation_visits v WHERE v.user_id = $1 AND v.project_id = $2 AND v.subject_kind = $3 AND v.subject_key = $4), now())::timestamptz AS since;

-- name: GetConvVisit :one
SELECT seen_at FROM conversation_visits WHERE user_id = $1 AND project_id = $2 AND subject_kind = $3 AND subject_key = $4;

-- name: MarkConvVisit :exec
INSERT INTO conversation_visits (user_id, project_id, subject_kind, subject_key) VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, project_id, subject_kind, subject_key) DO UPDATE SET since = now(), seen_at = now();

-- Los comentarios de otros, visibles, posteriores a since. total cuenta todos, también los que no caben.
-- name: ListUnseenComments :many
SELECT c.id, c.author_kind, c.author_name, c.body, c.created_at, count(*) OVER () AS total
FROM conv_comments c
WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text AND c.subject_key = sqlc.arg(subject_key)::text
  AND c.role = 'comment' AND c.deleted_at IS NULL AND c.pending_by IS NULL
  AND c.created_at > sqlc.arg(since)::timestamptz AND c.author_id IS DISTINCT FROM sqlc.arg(viewer)::uuid
  AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden')
ORDER BY c.created_at, c.id
LIMIT sqlc.arg(n)::int;

-- Las conversaciones visitadas de un proyecto que tienen comentarios de otros posteriores a la visita. hidden_too: quien
-- mira modera, y también cuenta las discusiones ocultas.
-- name: ListUnseenConversations :many
SELECT v.subject_kind, v.subject_key, count(*)::int AS new_comments, max(c.created_at)::timestamptz AS last_at
FROM conversation_visits v
JOIN conv_comments c ON c.project_id = v.project_id AND c.subject_kind = v.subject_kind AND c.subject_key = v.subject_key
WHERE v.user_id = sqlc.arg(viewer)::uuid AND v.project_id = sqlc.arg(project_id)::uuid
  AND c.role = 'comment' AND c.deleted_at IS NULL AND c.pending_by IS NULL AND c.created_at > v.seen_at
  AND c.author_id IS DISTINCT FROM sqlc.arg(viewer)::uuid
  AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden')
  AND (sqlc.arg(hidden_too)::boolean OR v.subject_kind <> 'discussion' OR NOT EXISTS (
    SELECT 1 FROM discussions d WHERE d.project_id = v.project_id AND d.hidden AND d.number::text = v.subject_key))
GROUP BY v.subject_kind, v.subject_key
ORDER BY last_at DESC
LIMIT 200;

-- Da por vistas de golpe las conversaciones de un tipo que quien llama ya había visitado en un proyecto.
-- name: MarkConvVisitsOfKind :exec
UPDATE conversation_visits SET since = now(), seen_at = now()
WHERE user_id = $1 AND project_id = $2 AND subject_kind = $3;
