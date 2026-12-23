-- name: SetAgentPause :execrows
UPDATE users SET paused_at = sqlc.arg(at)::timestamptz, paused_by = sqlc.arg(by_user)::uuid, pause_reason = sqlc.arg(reason)::text, updated_at = now()
WHERE id = sqlc.arg(id) AND kind = 'agent' AND paused_at IS NULL AND deleted_at IS NULL;

-- name: ClearAgentPause :execrows
UPDATE users SET paused_at = NULL, paused_by = NULL, pause_reason = '', updated_at = now()
WHERE id = sqlc.arg(id) AND kind = 'agent' AND paused_at IS NOT NULL;
