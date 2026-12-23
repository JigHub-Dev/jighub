-- Insignias publicadas a mano (internal/analysis/insignias.go).

-- name: ListProjectBadges :many
SELECT badge FROM project_badge WHERE project_id = @project_id ORDER BY badge;

-- name: ProjectBadgePublished :one
SELECT EXISTS (SELECT 1 FROM project_badge WHERE project_id = @project_id AND badge = @badge);

-- name: PublishProjectBadge :execrows
INSERT INTO project_badge (project_id, badge) VALUES (@project_id, @badge) ON CONFLICT (project_id, badge) DO NOTHING;

-- name: UnpublishProjectBadge :execrows
DELETE FROM project_badge WHERE project_id = @project_id AND badge = @badge;

-- name: GetProjectBadgeKey :one
SELECT key_hash, created_at FROM project_badge_key WHERE project_id = @project_id;

-- name: SetProjectBadgeKey :exec
INSERT INTO project_badge_key (project_id, key_hash) VALUES (@project_id, @key_hash)
ON CONFLICT (project_id) DO UPDATE SET key_hash = EXCLUDED.key_hash, created_at = now();

-- name: DeleteProjectBadgeKey :execrows
DELETE FROM project_badge_key WHERE project_id = @project_id;
