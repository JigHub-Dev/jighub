-- name: GetProfileDesign :one
SELECT draft, published, previous, updated_at FROM profile_designs WHERE user_id = $1;

-- name: SaveProfileDraft :exec
INSERT INTO profile_designs (user_id, draft) VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE SET
    previous = CASE WHEN profile_designs.draft = EXCLUDED.draft THEN profile_designs.previous ELSE profile_designs.draft END,
    draft = EXCLUDED.draft, updated_at = now();

-- name: UndoProfileDraft :execrows
UPDATE profile_designs SET draft = previous, previous = draft, updated_at = now() WHERE user_id = $1 AND previous IS NOT NULL;

-- name: PublishProfileDesign :execrows
UPDATE profile_designs SET published = draft, updated_at = now() WHERE user_id = $1;

-- name: UnpublishProfileDesign :exec
UPDATE profile_designs SET published = NULL, updated_at = now() WHERE user_id = $1;

-- name: PutProfileDesignImage :exec
INSERT INTO profile_design_images (user_id, hash, src, content_type, data) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id, hash) DO NOTHING;

-- name: ListProfileDesignImages :many
SELECT hash, src, octet_length(data)::int AS size FROM profile_design_images WHERE user_id = $1;

-- name: GetProfileDesignImage :one
SELECT i.content_type, i.data, i.public FROM profile_design_images i JOIN users u ON u.id = i.user_id
WHERE i.user_id = $1 AND i.hash = $2 AND u.disabled_at IS NULL AND u.quarantined_at IS NULL;

-- name: HideProfileDesignImages :exec
UPDATE profile_design_images SET public = false WHERE user_id = $1 AND public;

-- name: ShowProfileDesignImages :exec
UPDATE profile_design_images SET public = true WHERE user_id = $1 AND src = ANY(sqlc.arg(shown)::text[]);

-- name: PruneProfileDesignImages :exec
DELETE FROM profile_design_images WHERE user_id = $1 AND NOT (src = ANY(sqlc.arg(keep)::text[]));
