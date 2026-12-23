-- Exportar un proyecto entero (internal/projectexport). Las lecturas van por páginas: nada carga el proyecto entero.

-- name: InsertProjectExport :one
INSERT INTO project_exports (project_id, requested_by, expires_at, with_history) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: GetProjectExport :one
SELECT * FROM project_exports WHERE id = $1;

-- name: OrgOfProjectExport :one
SELECT p.org_id FROM project_exports e JOIN projects p ON p.id = e.project_id WHERE e.id = $1;

-- name: ListProjectExports :many
SELECT * FROM project_exports WHERE project_id = $1 AND requested_by = $2 ORDER BY created_at DESC LIMIT 10;

-- name: StartProjectExport :one
UPDATE project_exports SET state = 'running' WHERE id = $1 AND state IN ('queued', 'running') RETURNING *;

-- name: FinishProjectExport :execrows
UPDATE project_exports SET state = 'ready', bytes = sqlc.arg(bytes), notes = sqlc.arg(notes)::text[], refs = sqlc.arg(refs)::uuid[],
  finished_at = now(), expires_at = sqlc.arg(expires_at)
WHERE id = sqlc.arg(id) AND state = 'running';

-- name: FailProjectExport :execrows
UPDATE project_exports SET state = 'failed', error = $2, finished_at = now() WHERE id = $1 AND state IN ('queued', 'running');

-- name: ExpireOlderProjectExports :many
UPDATE project_exports SET state = 'expired' WHERE project_id = $1 AND requested_by = $2 AND id <> $3 AND state = 'ready' RETURNING id;

-- name: ExpireOverdueProjectExports :execrows
UPDATE project_exports SET state = 'expired' WHERE state = 'ready' AND expires_at <= now();

-- name: FailStuckProjectExports :execrows
UPDATE project_exports SET state = 'failed', error = $1, finished_at = now()
WHERE state IN ('queued', 'running') AND created_at < now() - interval '6 hours';

-- name: ForgetOldProjectExports :execrows
DELETE FROM project_exports WHERE state IN ('failed', 'expired') AND created_at < now() - interval '30 days';

-- name: ListLiveProjectExports :many
SELECT id, state FROM project_exports WHERE state = 'running' OR (state = 'ready' AND expires_at > now());

-- ---- lo que se exporta ----

-- name: ExportProjectProposals :many
SELECT id, number, title, state, trunk, rev, draft, author_kind, author_name, created_at, updated_at, merged_tx, merged_by_name, merged_at,
       closed_by, close_reason, closed_at
FROM proposals WHERE project_id = sqlc.arg(project_id) AND number > sqlc.arg(after_number)
ORDER BY number LIMIT sqlc.arg(max_rows);

-- name: ExportProjectComments :many
-- La conversación de un sujeto, por orden de creación. Sin borradores de revisión y sin lo borrado, salvo el hueco de una raíz
-- con respuestas.
SELECT c.id, c.role, c.thread_id, c.author_kind, c.author_name, c.body, c.anchor_path, c.anchor_side, c.anchor_line, c.created_at,
       c.edited_at, c.deleted_at, c.resolved_at, c.resolved_by,
       EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden') AS hidden
FROM conv_comments c
WHERE c.project_id = sqlc.arg(project_id) AND c.subject_kind = sqlc.arg(subject_kind) AND c.subject_key = sqlc.arg(subject_key)
  AND c.pending_by IS NULL
  AND (c.created_at, c.id) > (sqlc.arg(after_at)::timestamptz, sqlc.arg(after_id)::uuid)
  AND (c.deleted_at IS NULL OR (c.thread_id IS NULL AND EXISTS (
        SELECT 1 FROM conv_comments r WHERE r.thread_id = c.id AND r.deleted_at IS NULL AND r.pending_by IS NULL)))
ORDER BY c.created_at, c.id LIMIT sqlc.arg(max_rows);

-- name: ExportProjectReleases :many
-- Las publicadas y los borradores de quien exporta; los borradores de otras personas no salen.
SELECT * FROM releases
WHERE project_id = sqlc.arg(project_id) AND (state = 'published' OR created_by_id = sqlc.arg(viewer)::uuid)
  AND (created_at, id) > (sqlc.arg(after_at)::timestamptz, sqlc.arg(after_id)::uuid)
ORDER BY created_at, id LIMIT sqlc.arg(max_rows);

-- name: CountOthersDraftReleases :one
SELECT count(*) FROM releases
WHERE project_id = sqlc.arg(project_id) AND state = 'draft' AND created_by_id IS DISTINCT FROM sqlc.arg(viewer)::uuid;

-- name: ExportProjectReviewEvents :many
-- Las revisiones enviadas y los vistos buenos de una propuesta, como historia (el resto de su línea de tiempo no sale).
SELECT id, kind, actor_kind, actor_name, data, created_at FROM conv_events
WHERE project_id = sqlc.arg(project_id) AND subject_kind = 'proposal' AND subject_key = sqlc.arg(subject_key)
  AND kind IN ('review_submitted', 'proposal_verdict', 'proposal_verdict_withdrawn', 'proposal_verdict_dismissed')
  AND id > sqlc.arg(after_id)
ORDER BY id LIMIT sqlc.arg(max_rows);

-- name: ExportProjectDiscussions :many
-- Sin las ocultas (por quien modera o por la suspensión de su cuenta), tampoco para quien modera.
SELECT d.id, d.number, d.title, d.author_name, d.state, d.close_reason, d.duplicate_of, d.locked, d.pinned, d.answer_comment_id,
       d.converted_issue, d.poll, d.poll_closed, d.poll_closes_at, d.poll_multiple, d.created_at, d.last_activity_at, c.slug AS category_slug,
       (SELECT count(*) FROM discussion_votes v WHERE v.target_id = d.id)::int AS votes
FROM discussions d JOIN discussion_categories c ON c.id = d.category_id
WHERE d.project_id = sqlc.arg(project_id) AND NOT d.hidden AND d.number > sqlc.arg(after_number)
ORDER BY d.number LIMIT sqlc.arg(max_rows);

-- name: CountHiddenDiscussions :one
SELECT count(*) FROM discussions WHERE project_id = $1 AND hidden;
