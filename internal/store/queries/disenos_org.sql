-- El diseño propio de la página de una organización (internal/web/diseno_org.go).

-- name: GetOrgDesign :one
SELECT draft, published, previous, updated_at FROM org_designs WHERE org_id = $1;

-- name: SaveOrgDraft :exec
INSERT INTO org_designs (org_id, draft) VALUES ($1, $2)
ON CONFLICT (org_id) DO UPDATE SET
    previous = CASE WHEN org_designs.draft = EXCLUDED.draft THEN org_designs.previous ELSE org_designs.draft END,
    draft = EXCLUDED.draft, updated_at = now();

-- name: UndoOrgDraft :execrows
UPDATE org_designs SET draft = previous, previous = draft, updated_at = now() WHERE org_id = $1 AND previous IS NOT NULL;

-- name: PublishOrgDesign :execrows
UPDATE org_designs SET published = draft, updated_at = now() WHERE org_id = $1;

-- name: UnpublishOrgDesign :exec
UPDATE org_designs SET published = NULL, updated_at = now() WHERE org_id = $1;

-- name: PutOrgDesignImage :exec
INSERT INTO org_design_images (org_id, hash, src, content_type, data) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (org_id, hash) DO NOTHING;

-- name: ListOrgDesignImages :many
SELECT hash, src, octet_length(data)::int AS size FROM org_design_images WHERE org_id = $1;

-- name: GetOrgDesignImage :one
SELECT content_type, data, public FROM org_design_images WHERE org_id = $1 AND hash = $2;

-- name: HideOrgDesignImages :exec
UPDATE org_design_images SET public = false WHERE org_id = $1 AND public;

-- name: ShowOrgDesignImages :exec
UPDATE org_design_images SET public = true WHERE org_id = $1 AND src = ANY(sqlc.arg(shown)::text[]);

-- name: PruneOrgDesignImages :exec
DELETE FROM org_design_images WHERE org_id = $1 AND NOT (src = ANY(sqlc.arg(keep)::text[]));
