-- Reparto por tandas de los avisos a quien sigue (conv/discusiones_seguir.go). conv_comments.follow_after dice hasta qué
-- seguidor se llegó mientras quedan por avisar.

-- name: MarkFollowPending :exec
UPDATE conv_comments SET follow_after = '00000000-0000-0000-0000-000000000000' WHERE id = sqlc.arg(id);

-- name: LockFollowPending :one
-- La fila queda bloqueada hasta que la tanda confirma: dos pasadas no avisan a la vez. gone: el comentario ya no se enseña.
SELECT c.follow_after::uuid AS after,
       (c.deleted_at IS NOT NULL
        OR EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden'))::boolean AS gone
FROM conv_comments c
WHERE c.id = sqlc.arg(id) AND c.follow_after IS NOT NULL
FOR UPDATE OF c;

-- name: SetFollowAfter :exec
UPDATE conv_comments SET follow_after = sqlc.narg(after)::uuid WHERE id = sqlc.arg(id);

-- name: ListFollowPending :many
-- Los repartos sin terminar de los últimos tres días.
SELECT c.id, c.project_id, c.subject_kind, c.subject_key, p.org_id, p.slug AS project_slug, o.slug AS org_slug
FROM conv_comments c
JOIN projects p ON p.id = c.project_id
JOIN organizations o ON o.id = p.org_id
WHERE c.follow_after IS NOT NULL AND c.created_at > now() - interval '3 days'
ORDER BY c.created_at
LIMIT 500;
