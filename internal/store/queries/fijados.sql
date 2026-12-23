-- El comentario fijado de una conversación (internal/fijados). Borrado, oculto o pendiente, no se enseña.

-- name: GetConvPin :one
SELECT p.comment_id, p.created_at AS pinned_at, u.handle AS pinned_by, c.author_name, c.author_kind, c.body, c.created_at
FROM conversation_pins p
JOIN conv_comments c ON c.id = p.comment_id AND c.project_id = p.project_id AND c.subject_kind = p.subject_kind AND c.subject_key = p.subject_key
LEFT JOIN users u ON u.id = p.pinned_by
WHERE p.project_id = $1 AND p.subject_kind = $2 AND p.subject_key = $3 AND c.deleted_at IS NULL AND c.pending_by IS NULL
  AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden');

-- name: SetConvPin :execrows
INSERT INTO conversation_pins (project_id, subject_kind, subject_key, comment_id, pinned_by)
SELECT c.project_id, c.subject_kind, c.subject_key, c.id, sqlc.arg(pinned_by)::uuid
FROM conv_comments c
WHERE c.id = sqlc.arg(comment_id)::uuid AND c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text
  AND c.subject_key = sqlc.arg(subject_key)::text AND c.role = 'comment' AND c.deleted_at IS NULL AND c.pending_by IS NULL
  AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden')
ON CONFLICT (project_id, subject_kind, subject_key) DO UPDATE SET
    comment_id = EXCLUDED.comment_id, pinned_by = EXCLUDED.pinned_by, created_at = now();

-- name: DeleteConvPin :execrows
DELETE FROM conversation_pins WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3;
