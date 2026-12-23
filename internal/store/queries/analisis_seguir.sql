-- Avisos de cobertura que baja y errores nuevos (internal/analysis/seguir.go).

-- name: FollowAnalysis :exec
INSERT INTO analysis_follow (project_id, user_id) VALUES (@project_id, @user_id)
ON CONFLICT (project_id, user_id) DO NOTHING;

-- name: UnfollowAnalysis :exec
DELETE FROM analysis_follow WHERE project_id = @project_id AND user_id = @user_id;

-- name: IsFollowingAnalysis :one
SELECT EXISTS (SELECT 1 FROM analysis_follow WHERE project_id = @project_id AND user_id = @user_id);

-- name: ListAnalysisFollowers :many
SELECT user_id FROM analysis_follow WHERE project_id = @project_id ORDER BY created_at, user_id LIMIT @lim::int;
