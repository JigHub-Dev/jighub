-- Quién está en una conversación (internal/participantes). Quién puede leerla lo comprueba quien llama.

-- Quien abrió el issue, la propuesta o la discusión y, en una propuesta, quien dio un veredicto.
-- name: ListConvOpeners :many
SELECT i.author_kind::text AS author_kind, i.author_name::text AS author_name, false AS reviewed
FROM issues i
WHERE i.project_id = sqlc.arg(project_id)::uuid AND sqlc.arg(subject_kind)::text = 'issue' AND i.number::text = sqlc.arg(subject_key)::text
UNION ALL
SELECT p.author_kind::text, p.author_name::text, false
FROM proposals p
WHERE p.project_id = sqlc.arg(project_id)::uuid AND sqlc.arg(subject_kind)::text = 'proposal' AND p.number::text = sqlc.arg(subject_key)::text
UNION ALL
SELECT (CASE WHEN u.kind = 'agent' THEN 'agent' ELSE 'user' END)::text, d.author_name::text, false
FROM discussions d
LEFT JOIN users u ON u.id = d.author_id
WHERE d.project_id = sqlc.arg(project_id)::uuid AND sqlc.arg(subject_kind)::text = 'discussion' AND d.number::text = sqlc.arg(subject_key)::text
UNION ALL
SELECT (CASE WHEN u.kind = 'agent' THEN 'agent' ELSE 'user' END)::text, u.handle::text, true
FROM proposal_verdicts v
JOIN proposals p ON p.id = v.proposal_id AND p.project_id = v.project_id
JOIN users u ON u.id = v.reviewer_id
WHERE v.project_id = sqlc.arg(project_id)::uuid AND sqlc.arg(subject_kind)::text = 'proposal' AND p.number::text = sqlc.arg(subject_key)::text
  AND v.verdict <> 'comment';

-- Quien comentó, por orden de llegada. Lo borrado, lo pendiente de enviar y lo oculto por moderación no cuentan.
-- name: ListConvCommenters :many
SELECT c.author_kind, c.author_name, count(*) AS comments
FROM conv_comments c
WHERE c.project_id = sqlc.arg(project_id) AND c.subject_kind = sqlc.arg(subject_kind) AND c.subject_key = sqlc.arg(subject_key)
  AND c.role = 'comment' AND c.author_kind <> 'system' AND c.deleted_at IS NULL AND c.pending_by IS NULL
  AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden')
GROUP BY c.author_kind, c.author_name
ORDER BY min(c.created_at), c.author_name
LIMIT sqlc.arg(max_rows);
