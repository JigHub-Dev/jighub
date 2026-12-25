-- Resumen de una conversación hecho por un agente (internal/resumen).

-- name: GetConvSummary :one
SELECT s.agent_id, s.responsible_id, s.body, s.upto_at, s.created_at, s.withdrawn_at,
    a.handle AS agent_handle, r.handle AS responsible_handle
FROM conversation_summaries s
LEFT JOIN users a ON a.id = s.agent_id
LEFT JOIN users r ON r.id = s.responsible_id
WHERE s.project_id = $1 AND s.subject_kind = $2 AND s.subject_key = $3;

-- name: UpsertConvSummary :exec
INSERT INTO conversation_summaries (project_id, subject_kind, subject_key, agent_id, responsible_id, body, upto_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (project_id, subject_kind, subject_key) DO UPDATE SET
    agent_id = EXCLUDED.agent_id, responsible_id = EXCLUDED.responsible_id, body = EXCLUDED.body, upto_at = EXCLUDED.upto_at,
    created_at = now(), withdrawn_at = NULL;

-- name: DeleteConvSummary :execrows
DELETE FROM conversation_summaries WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3;

-- Los comentarios visibles que llegaron después de lo resumido, y lo ya resumido que se editó después.
-- name: ConvSummaryDrift :one
SELECT
    count(*) FILTER (WHERE c.role = 'comment' AND c.created_at > sqlc.arg(upto)::timestamptz AND c.deleted_at IS NULL AND c.pending_by IS NULL
        AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden'))::bigint AS fresh,
    count(*) FILTER (WHERE (c.role <> 'comment' OR c.created_at <= sqlc.arg(upto)::timestamptz) AND c.edited_at > sqlc.arg(upto)::timestamptz)::bigint AS edited
FROM conv_comments c
WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text AND c.subject_key = sqlc.arg(subject_key)::text;

-- Si desde que se leyó la conversación se borró, ocultó o eliminó algo de lo leído.
-- name: ConvSummaryOutrun :one
SELECT EXISTS (
    SELECT 1 FROM conv_comments c
    WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text AND c.subject_key = sqlc.arg(subject_key)::text
      AND (c.role <> 'comment' OR c.created_at <= sqlc.arg(since)::timestamptz)
      AND (c.deleted_at > sqlc.arg(since)::timestamptz OR c.purged_at > sqlc.arg(since)::timestamptz
        OR EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden' AND m.created_at > sqlc.arg(since)::timestamptz))
) AS outrun;

-- name: AddSummaryRequest :exec
INSERT INTO conversation_summary_requests (project_id, subject_kind, subject_key, user_id) VALUES ($1, $2, $3, $4)
ON CONFLICT DO NOTHING;

-- name: RemoveSummaryRequest :execrows
DELETE FROM conversation_summary_requests WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND user_id = $4;

-- name: HasSummaryRequest :one
SELECT EXISTS (SELECT 1 FROM conversation_summary_requests WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND user_id = $4) AS asked;

-- name: ListSummaryRequests :many
SELECT q.project_id, q.subject_kind, q.subject_key, q.created_at, p.slug AS project, o.slug AS org
FROM conversation_summary_requests q
JOIN projects p ON p.id = q.project_id
JOIN organizations o ON o.id = p.org_id
WHERE q.user_id = sqlc.arg(user_id)
  AND (q.created_at, q.project_id, q.subject_kind, q.subject_key) > (sqlc.arg(after_at)::timestamptz, sqlc.arg(after_project)::uuid, sqlc.arg(after_kind)::text, sqlc.arg(after_key)::text)
ORDER BY q.created_at, q.project_id, q.subject_kind, q.subject_key
LIMIT sqlc.arg(max_rows);
