-- Avisos a quien sigue un sujeto (internal/conv/seguidores.go).

-- name: SubjectMuters :many
SELECT user_id FROM conv_subscriptions
WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND state IN ('muted', 'muted_all');

-- name: HasUnreadFollowNotice :one
SELECT EXISTS (SELECT 1 FROM conv_notices
               WHERE project_id = sqlc.arg(project_id)::uuid AND subject_kind = sqlc.arg(subject_kind)::text
                 AND subject_key = sqlc.arg(subject_key)::text AND kind = sqlc.arg(kind)::text
                 AND recipient_user_id = sqlc.arg(user_id)::uuid AND read_at IS NULL);
