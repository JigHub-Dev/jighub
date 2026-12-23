-- Exportar los issues de un proyecto (internal/issueexport). Las lecturas van por páginas: nada carga el proyecto entero.

-- name: InsertIssueExport :one
INSERT INTO issue_exports (project_id, requested_by, expires_at, without_images) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: GetIssueExport :one
SELECT * FROM issue_exports WHERE id = $1;

-- name: OrgOfIssueExport :one
SELECT p.org_id FROM issue_exports e JOIN projects p ON p.id = e.project_id WHERE e.id = $1;

-- name: ListIssueExports :many
SELECT * FROM issue_exports WHERE project_id = $1 AND requested_by = $2 ORDER BY created_at DESC LIMIT 10;

-- name: StartIssueExport :one
UPDATE issue_exports SET state = 'running' WHERE id = $1 AND state IN ('queued', 'running') RETURNING *;

-- name: FinishIssueExport :execrows
UPDATE issue_exports SET state = 'ready', bytes = sqlc.arg(bytes), issues = sqlc.arg(issues), comments = sqlc.arg(comments),
  refs = sqlc.arg(refs)::uuid[], finished_at = now(), expires_at = sqlc.arg(expires_at),
  images = sqlc.arg(images), images_left = sqlc.arg(images_left)
WHERE id = sqlc.arg(id) AND state = 'running';

-- name: FailIssueExport :execrows
UPDATE issue_exports SET state = 'failed', error = $2, finished_at = now() WHERE id = $1 AND state IN ('queued', 'running');

-- name: ExpireOlderIssueExports :many
UPDATE issue_exports SET state = 'expired' WHERE project_id = $1 AND requested_by = $2 AND id <> $3 AND state = 'ready' RETURNING id;

-- name: ExpireOverdueIssueExports :execrows
UPDATE issue_exports SET state = 'expired' WHERE state = 'ready' AND expires_at <= now();

-- name: FailStuckIssueExports :execrows
UPDATE issue_exports SET state = 'failed', error = $1, finished_at = now()
WHERE state IN ('queued', 'running') AND created_at < now() - interval '6 hours';

-- name: ForgetOldIssueExports :execrows
DELETE FROM issue_exports WHERE state IN ('failed', 'expired') AND created_at < now() - interval '30 days';

-- Las filas cuyo archivo se conserva: el barrido borra cualquier otro (caducado, fallido, de un proyecto borrado o de un texto
-- borrado o eliminado, que caduca su fila con un disparador).
-- name: ListLiveIssueExports :many
SELECT id, state FROM issue_exports WHERE state = 'running' OR (state = 'ready' AND expires_at > now());

-- ---- lo que se exporta ----

-- name: ExportLastNumber :one
SELECT COALESCE((SELECT n.last_number FROM project_numbers n WHERE n.project_id = $1), 0)::integer AS last_number;

-- name: ExportIssuesPage :many
SELECT i.id, i.number, i.title, i.kind, i.state, i.close_reason, i.duplicate_of, i.status, i.accepted, i.author_kind, i.author_name,
       i.locked, i.lock_reason, i.pinned_at, i.created_at, i.updated_at, i.closed_at, i.closed_by, i.closed_by_tx, i.closed_by_project_id,
       i.estimate, i.due_on, COALESCE(m.title, '')::text AS milestone_title, COALESCE(ty.name, '')::text AS type_name
FROM issues i JOIN projects p ON p.id = i.project_id
LEFT JOIN milestones m ON m.id = i.milestone_id
LEFT JOIN issue_types ty ON ty.id = i.type_id AND ty.org_id = p.org_id
WHERE i.project_id = sqlc.arg(project_id) AND i.number > sqlc.arg(after_number)
ORDER BY i.number LIMIT sqlc.arg(max_rows);

-- name: ExportIssueLabels :many
SELECT la.subject_key, l.name FROM label_applications la JOIN labels l ON l.id = la.label_id
WHERE la.project_id = sqlc.arg(project_id) AND la.subject_kind = 'issue' AND la.subject_key = ANY (sqlc.arg(keys)::text[])
ORDER BY la.subject_key, lower(l.name);

-- name: ExportAssignees :many
SELECT issue_id, name, kind FROM issue_assignees WHERE issue_id = ANY (sqlc.arg(issue_ids)::uuid[]) ORDER BY issue_id, name;

-- name: ExportLabels :many
-- Las del proyecto y las de la organización puestas en algún issue suyo; las del proyecto delante de sus homónimas.
SELECT l.name, l.color, l.description FROM labels l
WHERE l.project_id = sqlc.arg(project_id)::uuid
   OR l.id IN (SELECT la.label_id FROM label_applications la WHERE la.project_id = sqlc.arg(project_id)::uuid AND la.subject_kind = 'issue')
ORDER BY lower(l.name), (l.project_id IS NULL) LIMIT sqlc.arg(max_rows);

-- name: ExportParents :many
SELECT ip.child_id, p.number AS parent_number, ip.position FROM issue_parents ip
JOIN issues c ON c.id = ip.child_id JOIN issues p ON p.id = ip.parent_id
WHERE ip.child_id = ANY (sqlc.arg(issue_ids)::uuid[]) AND p.project_id = c.project_id;

-- name: ExportBlockers :many
SELECT x.blocked_id, b.number AS blocker_number FROM issue_blocks x
JOIN issues b ON b.id = x.blocker_id JOIN issues d ON d.id = x.blocked_id
WHERE x.blocked_id = ANY (sqlc.arg(issue_ids)::uuid[]) AND b.project_id = d.project_id
ORDER BY x.blocked_id, b.number;

-- name: ExportLandLinks :many
-- Solo los cambios del propio proyecto: un @N de otro no dice nada en el destino.
SELECT issue_number, tx, rel, state FROM issue_land_links
WHERE project_id = sqlc.arg(project_id) AND issue_project_id = sqlc.arg(project_id) AND issue_number = ANY (sqlc.arg(numbers)::integer[])
ORDER BY issue_number, tx, rel;

-- name: ExportMilestones :many
SELECT title, description, due_on, state, created_by, created_at, closed_at FROM milestones
WHERE project_id = sqlc.arg(project_id) ORDER BY created_at, id LIMIT sqlc.arg(max_rows);

-- name: ExportTransfersFrom :many
SELECT from_number, to_project_id FROM issue_transfers WHERE from_project_id = $1;

-- name: ExportCommentsPage :many
-- Los de un issue, por orden de creación. Sin borradores de revisión y sin lo borrado, salvo el hueco de una raíz con respuestas.
SELECT c.id, c.role, c.thread_id, c.author_kind, c.author_name, c.body, c.created_at, c.edited_at, c.deleted_at, c.resolved_at, c.resolved_by,
       (h.comment_id IS NOT NULL)::boolean AS hidden, COALESCE(h.reason, '')::text AS hidden_reason
FROM conv_comments c
LEFT JOIN conv_moderation h ON h.comment_id = c.id AND h.kind = 'hidden'
WHERE c.project_id = sqlc.arg(project_id) AND c.subject_kind = 'issue' AND c.subject_key = sqlc.arg(subject_key)
  AND c.pending_by IS NULL
  AND (c.created_at, c.id) > (sqlc.arg(after_at)::timestamptz, sqlc.arg(after_id)::uuid)
  AND (c.deleted_at IS NULL OR (c.thread_id IS NULL AND EXISTS (
        SELECT 1 FROM conv_comments r WHERE r.thread_id = c.id AND r.deleted_at IS NULL AND r.pending_by IS NULL)))
ORDER BY c.created_at, c.id LIMIT sqlc.arg(max_rows);

-- name: ExportReactions :many
SELECT x.comment_id, x.emoji, x.handle, x.total FROM (
  SELECT r.comment_id, r.emoji, u.handle,
         row_number() OVER (PARTITION BY r.comment_id, r.emoji ORDER BY r.created_at, r.user_id) AS pos,
         count(*) OVER (PARTITION BY r.comment_id, r.emoji) AS total
  FROM conv_reactions r JOIN users u ON u.id = r.user_id
  WHERE r.comment_id = ANY (sqlc.arg(comment_ids)::uuid[])
) x WHERE x.pos <= sqlc.arg(max_names)::bigint
ORDER BY x.comment_id, x.emoji, x.pos;

-- name: ExportEventsPage :many
SELECT id, kind, actor_kind, actor_name, data, created_at FROM conv_events
WHERE project_id = sqlc.arg(project_id) AND subject_kind = 'issue' AND subject_key = sqlc.arg(subject_key) AND id > sqlc.arg(after_id)
ORDER BY id LIMIT sqlc.arg(max_rows);

-- name: ExportTrunkMarks :many
SELECT tx, kind, agent, landed_at FROM trunk_index
WHERE project_id = sqlc.arg(project_id) AND tx > sqlc.arg(after_tx) ORDER BY tx LIMIT sqlc.arg(max_rows);
