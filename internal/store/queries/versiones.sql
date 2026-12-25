-- name: ListReleases :many
SELECT * FROM releases WHERE project_id = $1 AND ($2::boolean OR state = 'published') ORDER BY COALESCE(published_at, created_at) DESC, tx DESC;

-- name: GetRelease :one
SELECT * FROM releases WHERE project_id = $1 AND lower(tag) = lower($2);

-- name: ListLatestCandidates :many
-- Entre ellas se elige «la última» (releases/latest.go).
SELECT tag, latest_marked_at FROM releases WHERE project_id = $1 AND state = 'published' AND NOT prerelease AND withdrawn_at IS NULL
ORDER BY published_at DESC, tx DESC;

-- name: MarkReleaseLatest :exec
UPDATE releases SET latest_marked_at = now() WHERE id = $1 AND state = 'published';

-- name: ClearLatestMarks :exec
UPDATE releases SET latest_marked_at = NULL WHERE project_id = $1 AND latest_marked_at IS NOT NULL;

-- name: WithdrawRelease :one
-- Retirada deja de ser «la última» aunque estuviera fijada. Repetirlo cambia el motivo y conserva la fecha.
UPDATE releases SET withdrawn_at = COALESCE(withdrawn_at, now()), withdrawn_reason = sqlc.arg(reason)::text, latest_marked_at = NULL
WHERE id = sqlc.arg(id) AND state = 'published' RETURNING *;

-- name: WithdrawnReleaseAt :one
-- La etiqueta de una versión retirada en ese @N de ese tronco, si la hay.
SELECT tag FROM releases WHERE project_id = sqlc.arg(project_id) AND trunk = sqlc.arg(trunk)::text AND tx = sqlc.arg(tx)::bigint
  AND state = 'published' AND withdrawn_at IS NOT NULL ORDER BY withdrawn_at, tag LIMIT 1;

-- name: RestoreRelease :one
UPDATE releases SET withdrawn_at = NULL, withdrawn_reason = '' WHERE id = $1 AND withdrawn_at IS NOT NULL RETURNING *;

-- name: PreviousRelease :one
SELECT * FROM releases WHERE project_id = $1 AND trunk = $2 AND state = 'published' AND tx < $3
ORDER BY tx DESC, published_at DESC LIMIT 1;

-- name: PreviousReleaseAt :one
-- La publicada que llega más lejos en principal sin pasar de `before` (excluido): por su @N, o por aquel del que nació su tronco.
SELECT * FROM releases
WHERE project_id = sqlc.arg(project_id)::uuid AND state = 'published'
  AND (CASE WHEN trunk = 'principal' THEN tx ELSE base_tx END) < sqlc.arg(before)::bigint
ORDER BY (CASE WHEN trunk = 'principal' THEN tx ELSE base_tx END) DESC, (trunk = 'principal') DESC, published_at DESC, tx DESC
LIMIT 1;

-- name: InsertRelease :one
INSERT INTO releases (project_id, trunk, tag, tx, prev_tag, prev_tx, title, notes_md, summary, state, prerelease, created_by, created_by_id, published_at, base_tx, prev_trunk)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, CASE WHEN $10 = 'published' THEN now() END, $14, $15)
RETURNING *;

-- name: UpdateRelease :one
-- Solo se escribe lo que llega (NULL: se queda): dos cambios a la vez sobre campos distintos no se pisan.
UPDATE releases SET title = COALESCE(sqlc.narg(title)::text, title), notes_md = COALESCE(sqlc.narg(notes_md)::text, notes_md),
       prerelease = COALESCE(sqlc.narg(prerelease)::boolean, prerelease)
WHERE id = sqlc.arg(id) RETURNING *;

-- name: PublishRelease :one
UPDATE releases SET state = 'published', published_at = now(), summary = $2, publish_at = NULL, publish_error = ''
WHERE id = $1 AND state = 'draft' RETURNING *;

-- name: ScheduleRelease :one
-- Solo un borrador: publicado o borrado entretanto, no queda nada que programar.
UPDATE releases SET publish_at = sqlc.arg(publish_at)::timestamptz, publish_by = sqlc.arg(publish_by)::uuid,
       publish_token = sqlc.narg(publish_token)::uuid, publish_session = sqlc.narg(publish_session)::uuid, publish_error = '',
       publish_close_milestone = sqlc.arg(publish_close_milestone)::boolean
WHERE id = sqlc.arg(id) AND state = 'draft' RETURNING *;

-- name: UnscheduleRelease :one
UPDATE releases SET publish_at = NULL, publish_by = NULL, publish_token = NULL, publish_session = NULL, publish_error = '', publish_close_milestone = false
WHERE id = $1 AND state = 'draft' RETURNING *;

-- name: ListDueReleases :many
SELECT * FROM releases WHERE state = 'draft' AND publish_at <= sqlc.arg(now)::timestamptz ORDER BY publish_at LIMIT 50;

-- name: GiveUpScheduledRelease :execrows
-- Deja dicho por qué no salió, salvo que entretanto se cancelara o se pusiera otra hora.
UPDATE releases SET publish_at = NULL, publish_error = sqlc.arg(why)::text
WHERE id = sqlc.arg(id) AND state = 'draft' AND publish_at = sqlc.arg(publish_at)::timestamptz;

-- name: DeleteDraftRelease :execrows
DELETE FROM releases WHERE id = $1 AND state = 'draft';

-- name: ListReleaseAssets :many
SELECT * FROM release_assets WHERE release_id = $1 ORDER BY format;

-- name: ListAssetsOfReleases :many
SELECT * FROM release_assets WHERE release_id = ANY(sqlc.arg(releases)::uuid[]) ORDER BY release_id, format;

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
SELECT t.of_tx FROM trunk_index t WHERE t.project_id = $1 AND (t.kind = 'revert' OR t.declared_at IS NOT NULL) AND t.of_tx > $2 AND t.of_tx <= $3
UNION ALL
SELECT u.of_tx FROM proposal_undos u WHERE u.project_id = $1 AND u.of_tx > $2 AND u.of_tx <= $3;

-- name: ResetReleaseAsset :one
UPDATE release_assets SET state = 'pending', error = '', size = 0, sha256 = '', storage_key = '', built_at = NULL WHERE id = $1 RETURNING *;

-- name: SetReleaseDates :one
-- Fechas de origen de una versión importada de otro sistema (internal/migrate).
UPDATE releases SET created_at = $2, published_at = CASE WHEN state = 'published' THEN $3 ELSE NULL::timestamptz END WHERE id = $1 RETURNING *;

-- name: CountReleases :one
SELECT count(*)::int FROM releases WHERE project_id = $1;

-- name: ListReleaseHeads :many
-- ListReleases sin las notas ni el resumen, que juntos pueden sumar decenas de MiB: para las listas que no los enseñan.
SELECT id, tag, tx, trunk, base_tx, prev_tag, prev_tx, prev_trunk, title, state, prerelease, created_by, created_at, published_at, withdrawn_at, withdrawn_reason
FROM releases WHERE project_id = $1 AND ($2::boolean OR state = 'published') ORDER BY COALESCE(published_at, created_at) DESC, tx DESC;

-- name: ListReleasesPublishedSince :many
-- Lo publicado desde `since`, para las tareas «al publicar»; lo cubre releases_pub_idx.
SELECT tx, trunk, published_at FROM releases
WHERE project_id = sqlc.arg(project_id)::uuid AND state = 'published' AND published_at >= sqlc.arg(since)::timestamptz
ORDER BY published_at DESC, tx DESC;

-- name: ListReleaseHeadsAfter :many
-- ListReleaseHeads por páginas, para la API: las n que siguen a la de (after_at, after_tx, after_id); con after_id a ceros, las primeras.
SELECT id, tag, tx, trunk, base_tx, prev_tag, prev_tx, prev_trunk, title, state, prerelease, created_by, created_at, published_at, withdrawn_at, withdrawn_reason
FROM releases
WHERE project_id = sqlc.arg(project_id)::uuid AND (sqlc.arg(drafts)::boolean OR state = 'published')
  AND (sqlc.arg(after_id)::uuid = '00000000-0000-0000-0000-000000000000'
       OR (COALESCE(published_at, created_at), tx, id) < (sqlc.arg(after_at)::timestamptz, sqlc.arg(after_tx)::bigint, sqlc.arg(after_id)::uuid))
ORDER BY COALESCE(published_at, created_at) DESC, tx DESC, id DESC LIMIT sqlc.arg(n)::int;

-- name: ListReleasesPage :many
-- La lista de la web, por páginas: sin las notas y, del resumen, solo cuántos cambios y tareas trae.
SELECT id, tag, tx, trunk, base_tx, prev_tag, prev_tx, prev_trunk, title, state, prerelease, created_by, created_at, published_at, withdrawn_at, withdrawn_reason,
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
-- Las publicadas que pueden llevar ese @N de principal: las de principal cortadas en él o después, y todas las cortadas en un
-- tronco de versión, porque se les pudo llevar o revertir antes del corte (lo dice trunks.Chain.At). La más vieja primero; la de un
-- tronco nacido antes del @N cuenta desde él.
SELECT tag, tx, prerelease, trunk, base_tx FROM releases
WHERE project_id = sqlc.arg(project_id)::uuid AND state = 'published' AND withdrawn_at IS NULL
  AND (trunk <> 'principal' OR tx >= sqlc.arg(since)::bigint)
ORDER BY GREATEST(CASE WHEN trunk = 'principal' THEN tx ELSE base_tx END, sqlc.arg(since)::bigint), published_at LIMIT 200;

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

-- name: ReleaseNoteEarlierAuthors :many
-- De esos nombres de agente o persona, los que ya habían entrado algo (o a quienes ya se les había unido una propuesta) antes de
-- ese @N: para decir quién contribuye por primera vez.
SELECT DISTINCT t.agent, coalesce(t.human, '')::text AS human FROM trunk_index t
WHERE t.project_id = sqlc.arg(project_id)::uuid AND (t.kind = 'land' OR t.declared_at IS NOT NULL AND t.of_tx IS NULL) AND t.tx < sqlc.arg(before)::bigint
  AND (t.agent = ANY(sqlc.arg(names)::text[]) OR t.human = ANY(sqlc.arg(names)::text[]))
UNION
SELECT pr.author_name, ''::text FROM proposals pr
WHERE pr.project_id = sqlc.arg(project_id)::uuid AND pr.state = 'merged' AND pr.merged_tx < sqlc.arg(before)::bigint
  AND pr.author_name = ANY(sqlc.arg(names)::text[]);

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
