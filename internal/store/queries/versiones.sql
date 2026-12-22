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

-- name: ListReleasesPage :many
-- La lista de la web, por páginas: sin las notas y, del resumen, solo cuántos cambios y tareas trae.
SELECT id, tag, tx, trunk, prev_tag, prev_tx, title, state, prerelease, created_by, created_at, published_at,
    COALESCE((summary->>'total')::int, 0)::int AS changes,
    (CASE WHEN jsonb_typeof(summary->'tasks') = 'array' THEN jsonb_array_length(summary->'tasks') ELSE 0 END)::int AS tasks
FROM releases
WHERE project_id = sqlc.arg(project_id)::uuid AND (sqlc.arg(drafts)::boolean OR state = 'published')
ORDER BY
    CASE WHEN sqlc.arg(oldest)::boolean THEN COALESCE(published_at, created_at) END ASC,
    CASE WHEN sqlc.arg(oldest)::boolean THEN tx END ASC,
    CASE WHEN NOT sqlc.arg(oldest)::boolean THEN COALESCE(published_at, created_at) END DESC,
    CASE WHEN NOT sqlc.arg(oldest)::boolean THEN tx END DESC
LIMIT sqlc.arg(n)::int OFFSET sqlc.arg(skip)::int;

-- name: ListReleasesNewest :many
-- Las n publicadas más nuevas, enteras: el feed Atom.
SELECT * FROM releases WHERE project_id = sqlc.arg(project_id)::uuid AND state = 'published'
ORDER BY COALESCE(published_at, created_at) DESC, tx DESC LIMIT sqlc.arg(n)::int;

-- name: ReleasesContaining :many
-- Las versiones publicadas cortadas en ese cambio o después, la más vieja primero.
SELECT tag, tx, prerelease FROM releases
WHERE project_id = sqlc.arg(project_id)::uuid AND trunk = sqlc.arg(trunk)::text AND state = 'published' AND tx >= sqlc.arg(since)::bigint
ORDER BY tx, published_at LIMIT 50;

-- name: ReleaseNoteProposals :many
-- Las propuestas de este proyecto que entraron en esos @N, para las notas generadas de una versión. hidden: la moderación ocultó su
-- descripción, y entonces de ella no se cuenta nada (ni el motivo del cambio, que lleva su título).
SELECT p.number, p.title, p.merged_tx::bigint AS merged_tx, p.author_name,
    (EXISTS (SELECT 1 FROM conv_comments c JOIN conv_moderation h ON h.comment_id = c.id AND h.kind = 'hidden'
             WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = p.number::text
               AND c.role = 'description'))::boolean AS hidden
FROM proposals p
WHERE p.project_id = sqlc.arg(project_id)::uuid AND p.state = 'merged' AND p.merged_tx = ANY(sqlc.arg(txs)::bigint[])
ORDER BY p.number;

-- name: ReleaseNoteIssues :many
-- Los issues que cerraron esos cambios. Solo los del mismo proyecto (los de otro pueden ser privados) y sin los que la moderación
-- ocultó: las notas las lee cualquiera que vea el proyecto.
SELECT DISTINCT i.number, i.title, l.tx
FROM issue_land_links l
JOIN issues i ON i.project_id = l.issue_project_id AND i.number = l.issue_number
WHERE l.project_id = sqlc.arg(project_id)::uuid AND l.issue_project_id = sqlc.arg(project_id)::uuid
  AND l.tx = ANY(sqlc.arg(txs)::bigint[]) AND l.rel = 'fixes' AND l.state = 'closed'
  AND i.state = 'closed' AND i.close_reason = 'resolved'
  AND NOT EXISTS (SELECT 1 FROM conv_comments c JOIN conv_moderation h ON h.comment_id = c.id AND h.kind = 'hidden'
                  WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = i.number::text
                    AND c.role = 'description')
ORDER BY i.number, l.tx;

-- name: GetReleaseNoteSettings :one
SELECT * FROM release_note_settings WHERE project_id = $1;

-- name: UpsertReleaseNoteSettings :exec
INSERT INTO release_note_settings (project_id, sections, exclude) VALUES ($1, $2, $3)
ON CONFLICT (project_id) DO UPDATE SET sections = EXCLUDED.sections, exclude = EXCLUDED.exclude, updated_at = now();

-- name: DeleteReleaseNoteSettings :exec
DELETE FROM release_note_settings WHERE project_id = $1;
