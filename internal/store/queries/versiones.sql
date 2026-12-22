-- name: ListReleases :many
SELECT * FROM releases WHERE project_id = $1 AND ($2::boolean OR state = 'published') ORDER BY COALESCE(published_at, created_at) DESC, tx DESC;

-- name: GetRelease :one
SELECT * FROM releases WHERE project_id = $1 AND lower(tag) = lower($2);

-- name: LatestRelease :one
SELECT * FROM releases WHERE project_id = $1 AND state = 'published' AND NOT prerelease
ORDER BY published_at DESC, tx DESC LIMIT 1;

-- name: PreviousRelease :one
SELECT * FROM releases WHERE project_id = $1 AND trunk = $2 AND state = 'published' AND tx < $3
ORDER BY tx DESC, published_at DESC LIMIT 1;

-- name: InsertRelease :one
INSERT INTO releases (project_id, trunk, tag, tx, prev_tag, prev_tx, title, notes_md, summary, state, prerelease, created_by, created_by_id, published_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, CASE WHEN $10 = 'published' THEN now() END)
RETURNING *;

-- name: UpdateRelease :one
-- Solo se escribe lo que llega (NULL: se queda): dos cambios a la vez sobre campos distintos no se pisan.
UPDATE releases SET title = COALESCE(sqlc.narg(title)::text, title), notes_md = COALESCE(sqlc.narg(notes_md)::text, notes_md),
       prerelease = COALESCE(sqlc.narg(prerelease)::boolean, prerelease)
WHERE id = sqlc.arg(id) RETURNING *;

-- name: PublishRelease :one
UPDATE releases SET state = 'published', published_at = now(), summary = $2 WHERE id = $1 AND state = 'draft' RETURNING *;

-- name: DeleteDraftRelease :execrows
DELETE FROM releases WHERE id = $1 AND state = 'draft';

-- name: ListReleaseAssets :many
SELECT * FROM release_assets WHERE release_id = $1 ORDER BY format;

-- name: GetReleaseAsset :one
SELECT * FROM release_assets WHERE release_id = $1 AND name = $2;

-- name: UpsertReleaseAsset :one
INSERT INTO release_assets (release_id, format, name, state)
VALUES ($1, $2, $3, 'pending')
ON CONFLICT (release_id, format) DO UPDATE SET state = CASE WHEN release_assets.state = 'ready' THEN 'ready' ELSE 'pending' END
RETURNING *;

-- name: FinishReleaseAsset :exec
UPDATE release_assets SET state = 'ready', size = $2, sha256 = $3, storage_key = $4, error = '', built_at = now() WHERE id = $1;

-- name: FailReleaseAsset :exec
UPDATE release_assets SET state = 'failed', error = $2 WHERE id = $1;

-- name: RevertedInRange :many
SELECT of_tx FROM trunk_index WHERE project_id = $1 AND kind = 'revert' AND of_tx > $2 AND of_tx <= $3;

-- name: ResetReleaseAsset :one
UPDATE release_assets SET state = 'pending', error = '', size = 0, sha256 = '', storage_key = '', built_at = NULL WHERE id = $1 RETURNING *;

-- name: SetReleaseDates :one
-- Fechas de origen de una versión importada de otro sistema (internal/migrate).
UPDATE releases SET created_at = $2, published_at = CASE WHEN state = 'published' THEN $3 ELSE NULL::timestamptz END WHERE id = $1 RETURNING *;

-- name: CountReleases :one
SELECT count(*)::int FROM releases WHERE project_id = $1;

-- name: ListReleaseHeads :many
-- ListReleases sin las notas ni el resumen, que juntos pueden sumar decenas de MiB: para las listas que no los enseñan.
SELECT id, tag, tx, trunk, prev_tag, prev_tx, title, state, prerelease, created_by, created_at, published_at
FROM releases WHERE project_id = $1 AND ($2::boolean OR state = 'published') ORDER BY COALESCE(published_at, created_at) DESC, tx DESC;
