-- Acciones de la cola de moderación (internal/accounts/moderacion_acciones.go).

-- name: ModerationHoldsProject :one
SELECT EXISTS (SELECT 1 FROM moderation_actions WHERE project_id = sqlc.arg(project_id)::uuid AND undone_at IS NULL);
