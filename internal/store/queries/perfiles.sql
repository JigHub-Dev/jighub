-- name: SetUserProfileReadme :exec
UPDATE users SET profile_readme = $2 WHERE id = $1;

-- name: SetOrgProfileReadme :exec
UPDATE organizations SET profile_readme = $2 WHERE id = $1;

-- name: SetUserAbout :exec
UPDATE users SET company = $2, location = $3, updated_at = now() WHERE id = $1;

-- name: UpsertAvatar :exec
INSERT INTO avatars (user_id, hash, content_type, large, small) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id) DO UPDATE SET hash = EXCLUDED.hash, content_type = EXCLUDED.content_type,
    large = EXCLUDED.large, small = EXCLUDED.small, updated_at = now();

-- name: DeleteAvatar :execrows
DELETE FROM avatars WHERE user_id = $1;

-- name: GetAvatar :one
SELECT a.content_type, a.large, a.small FROM avatars a JOIN users u ON u.id = a.user_id WHERE a.hash = $1 AND u.disabled_at IS NULL AND u.quarantined_at IS NULL LIMIT 1;

-- name: GetUserAvatarHash :one
SELECT hash FROM avatars WHERE user_id = $1;

-- name: ListAvatarRefs :many
SELECT u.handle, u.kind, a.hash FROM avatars a JOIN users u ON u.id = a.user_id WHERE u.disabled_at IS NULL AND u.quarantined_at IS NULL;
