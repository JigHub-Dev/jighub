-- Tableros de planificación (internal/boards, docs/TABLEROS.md).

-- name: NextBoardNumber :one
INSERT INTO board_numbers (org_id, last_number) VALUES ($1, 1)
ON CONFLICT (org_id) DO UPDATE SET last_number = board_numbers.last_number + 1
RETURNING last_number;

-- name: InsertBoard :one
INSERT INTO boards (org_id, number, title, description, visibility, created_by, created_by_name)
VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING *;

-- name: GetBoard :one
SELECT * FROM boards WHERE org_id = $1 AND number = $2;

-- name: ListBoards :many
SELECT * FROM boards WHERE org_id = $1 ORDER BY (closed_at IS NOT NULL), updated_at DESC;

-- Cuántos ítems tiene cada tablero por proyecto (sin proyecto: los borradores). Quien lista suma solo los de proyectos que
-- puede leer, para que la cifra no delate lo que no ve (docs/TABLEROS.md).
-- name: CountBoardItems :many
SELECT bi.board_id, bi.project_id, count(*)::bigint AS n
FROM board_items bi JOIN boards b ON b.id = bi.board_id WHERE b.org_id = $1 AND bi.archived_at IS NULL
GROUP BY bi.board_id, bi.project_id;

-- name: UpdateBoard :one
UPDATE boards SET title = $2, description = $3, visibility = $4, updated_at = now() WHERE id = $1 RETURNING *;

-- name: SetBoardArchiveAfter :exec
UPDATE boards SET archive_after_days = $2 WHERE id = $1;

-- name: SetBoardClosed :one
UPDATE boards SET closed_at = CASE WHEN sqlc.arg(closed)::boolean THEN now() ELSE NULL END, updated_at = now() WHERE id = sqlc.arg(id) RETURNING *;

-- name: TouchBoard :exec
UPDATE boards SET updated_at = now() WHERE id = $1;

-- name: DeleteBoard :exec
DELETE FROM boards WHERE id = $1;

-- ---- ítems ----

-- name: InsertBoardIssueItem :one
INSERT INTO board_items (board_id, project_id, issue_number, position, added_by, seen_state)
VALUES ($1, $2, $3, $4, $5, (SELECT state FROM issues WHERE project_id = $2 AND number = $3))
ON CONFLICT DO NOTHING RETURNING *;

-- name: InsertBoardDraftItem :one
INSERT INTO board_items (board_id, title, body, position, added_by) VALUES ($1, $2, $3, $4, $5) RETURNING *;

-- name: GetBoardItem :one
SELECT * FROM board_items WHERE board_id = $1 AND id = $2;

-- Lo primero que bloquea quien cobra por un borrador (editarlo, convertirlo): la fila de origen antes que el cupo.
-- name: LockBoardItem :one
SELECT * FROM board_items WHERE board_id = $1 AND id = $2 FOR UPDATE;

-- name: DeleteBoardItem :exec
DELETE FROM board_items WHERE board_id = $1 AND id = $2;

-- name: SetBoardItemPosition :exec
UPDATE board_items SET position = $3 WHERE board_id = $1 AND id = $2;

-- Orden manual: la posición nueva de un ítem se calcula entre dos vecinos que se piden en la misma transacción (con el tablero
-- bloqueado), así dos personas que reordenan a la vez no se pisan.
-- name: LockBoardRow :one
SELECT id FROM boards WHERE id = $1 FOR UPDATE;

-- name: BoardPositionBefore :one
SELECT coalesce(max(position), sqlc.arg(pos)::float8 - 1024)::float8 AS position FROM board_items
WHERE board_id = sqlc.arg(board_id) AND id <> sqlc.arg(skip) AND position < sqlc.arg(pos)::float8;

-- name: BoardPositionAfter :one
SELECT coalesce(min(position), sqlc.arg(pos)::float8 + 1024)::float8 AS position FROM board_items
WHERE board_id = sqlc.arg(board_id) AND id <> sqlc.arg(skip) AND position > sqlc.arg(pos)::float8;

-- name: RebalanceBoardPositions :exec
UPDATE board_items bi SET position = r.rn * 1024
FROM (SELECT x.id, (row_number() OVER (ORDER BY x.position, x.added_at, x.id))::float8 AS rn FROM board_items x WHERE x.board_id = $1) r
WHERE bi.id = r.id;

-- name: BoardMaxPosition :one
SELECT coalesce(max(position), 0)::float8 FROM board_items WHERE board_id = $1;

-- name: UpdateBoardDraft :one
UPDATE board_items SET title = $3, body = $4 WHERE board_id = $1 AND id = $2 AND project_id IS NULL RETURNING *;

-- name: ConvertBoardDraft :one
UPDATE board_items SET project_id = $3, issue_number = $4, title = '', body = '',
       seen_state = (SELECT state FROM issues WHERE project_id = $3 AND number = $4)
WHERE board_items.board_id = $1 AND board_items.id = $2 AND board_items.project_id IS NULL RETURNING *;

-- Cuántos ítems sin archivar de issues hay por proyecto, sin los proyectos que tienen los issues apagados: con eso se sabe
-- qué proyectos hay que mirar si se leen y cuántos ítems quedan ocultos.
-- name: CountBoardItemsByProject :many
SELECT x.project_id, x.n FROM (
  SELECT bi.project_id, count(*)::bigint AS n FROM board_items bi
  WHERE bi.board_id = $1 AND bi.archived_at IS NULL AND bi.project_id IS NOT NULL GROUP BY bi.project_id) x
WHERE jighub_asunto_abierto(x.project_id, 'issue');

-- solo: nada más que esos ítems (la tanda que se va a enseñar); sin él, todos.
-- name: ListBoardItems :many
SELECT bi.id, bi.board_id, bi.project_id, bi.issue_number, bi.title AS draft_title, bi.body AS draft_body, bi.position, bi.added_by, bi.added_at, bi.seen_state,
       i.title AS issue_title, i.kind AS issue_kind, i.state AS issue_state, i.close_reason, i.status AS issue_status,
       i.author_name AS issue_author, i.author_kind AS issue_author_kind, i.created_at AS issue_created_at, i.updated_at AS issue_updated_at, i.closed_at AS issue_closed_at,
       m.title AS milestone_title, m.id AS milestone_id, m.due_on AS milestone_due, p.slug AS project_slug, p.name AS project_name, p.visibility AS project_visibility,
       ty.name AS type_name, ty.color AS type_color,
       i.estimate AS issue_estimate, pe.scale AS estimate_scale, i.due_on AS issue_due,
       COALESCE(i.accepted, false)::boolean AS issue_accepted
FROM board_items bi
LEFT JOIN issues i ON i.project_id = bi.project_id AND i.number = bi.issue_number
LEFT JOIN milestones m ON m.id = i.milestone_id AND m.project_id = i.project_id
LEFT JOIN projects p ON p.id = bi.project_id
LEFT JOIN issue_types ty ON ty.id = i.type_id AND ty.org_id = p.org_id
LEFT JOIN project_estimates pe ON pe.project_id = bi.project_id
WHERE bi.board_id = sqlc.arg(board_id) AND bi.archived_at IS NULL
  AND (sqlc.narg(solo)::uuid[] IS NULL OR bi.id = ANY(sqlc.narg(solo)::uuid[]))
  AND (bi.issue_number IS NULL OR jighub_asunto_abierto(bi.project_id, 'issue')) -- issues apagados: la tarjeta vuelve al encenderlos
ORDER BY bi.position, bi.added_at, bi.id;

-- name: ListBoardItemAssignees :many
SELECT bi.id AS item_id, a.name, a.kind
FROM board_items bi
JOIN issues i ON i.project_id = bi.project_id AND i.number = bi.issue_number
JOIN issue_assignees a ON a.issue_id = i.id
WHERE bi.board_id = sqlc.arg(board_id) AND (sqlc.narg(solo)::uuid[] IS NULL OR bi.id = ANY(sqlc.narg(solo)::uuid[]))
ORDER BY a.assigned_at, a.name;

-- Los issues abiertos que bloquean a cada ítem. Solo los de su mismo proyecto: quien ve el ítem puede ver lo que lo bloquea.
-- name: ListBoardItemBlockers :many
SELECT bi.id AS item_id, b.number AS blocker_number
FROM board_items bi
JOIN issues i ON i.project_id = bi.project_id AND i.number = bi.issue_number
JOIN issue_blocks x ON x.blocked_id = i.id
JOIN issues b ON b.id = x.blocker_id AND b.project_id = i.project_id AND b.state = 'open'
WHERE bi.board_id = sqlc.arg(board_id) AND bi.archived_at IS NULL
  AND (sqlc.narg(solo)::uuid[] IS NULL OR bi.id = ANY(sqlc.narg(solo)::uuid[]))
ORDER BY b.number;

-- name: ItemsOfIssue :many
SELECT bi.id, bi.board_id, bi.seen_state FROM board_items bi JOIN boards b ON b.id = bi.board_id
WHERE bi.project_id = $1 AND bi.issue_number = $2 AND b.closed_at IS NULL;

-- name: ItemsToReconcile :many
SELECT bi.id, bi.board_id, i.state AS issue_state, bi.seen_state
FROM board_items bi JOIN issues i ON i.project_id = bi.project_id AND i.number = bi.issue_number
WHERE bi.board_id = $1 AND bi.seen_state IS DISTINCT FROM i.state;

-- name: SetItemSeenState :exec
UPDATE board_items SET seen_state = $2 WHERE id = $1;

-- name: SearchIssuesInProjects :many
SELECT i.project_id, i.number, i.title, i.state, i.kind, p.slug AS project_slug, p.name AS project_name
FROM issues i JOIN projects p ON p.id = i.project_id
WHERE i.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND NOT p.issues_off
  AND (sqlc.arg(only_project)::uuid = '00000000-0000-0000-0000-000000000000' OR i.project_id = sqlc.arg(only_project))
  AND (sqlc.arg(only_number)::integer = 0 OR i.number = sqlc.arg(only_number))
  AND (sqlc.arg(text)::text = '' OR i.title ILIKE '%' || sqlc.arg(text) || '%')
ORDER BY (i.state = 'open') DESC, i.updated_at DESC
LIMIT sqlc.arg(max_rows);

-- name: ProjectIssueByRef :one
SELECT i.project_id, i.number, i.title, i.state FROM issues i WHERE i.project_id = $1 AND i.number = $2 AND jighub_asunto_abierto(i.project_id, 'issue');

-- ---- campos ----

-- name: InsertBoardField :one
INSERT INTO board_fields (board_id, name, kind, position, iter_days, iter_start)
VALUES ($1, $2, $3, (SELECT coalesce(max(position), 0) + 1 FROM board_fields WHERE board_id = $1), $4, $5) RETURNING *;

-- name: ListBoardFields :many
SELECT * FROM board_fields WHERE board_id = $1 ORDER BY position, created_at;

-- name: GetBoardField :one
SELECT * FROM board_fields WHERE board_id = $1 AND id = $2;

-- name: RenameBoardField :one
UPDATE board_fields SET name = $3 WHERE board_id = $1 AND id = $2 RETURNING *;

-- name: DeleteBoardField :exec
DELETE FROM board_fields WHERE board_id = $1 AND id = $2;

-- name: InsertBoardOption :one
INSERT INTO board_options (field_id, name, color, description, position)
VALUES ($1, $2, $3, $4, (SELECT coalesce(max(position), 0) + 1 FROM board_options WHERE field_id = $1)) RETURNING *;

-- name: ListBoardOptions :many
SELECT o.* FROM board_options o JOIN board_fields f ON f.id = o.field_id WHERE f.board_id = $1 ORDER BY o.field_id, o.position;

-- name: GetBoardOption :one
SELECT o.* FROM board_options o JOIN board_fields f ON f.id = o.field_id WHERE f.board_id = $1 AND o.id = $2;

-- name: UpdateBoardOption :one
UPDATE board_options SET name = $2, color = $3, description = $4 WHERE id = $1 RETURNING *;

-- name: SetBoardOptionCloses :exec
UPDATE board_options SET closes_issue = $2 WHERE id = $1;

-- name: DeleteBoardOption :exec
DELETE FROM board_options WHERE id = $1;

-- name: InsertBoardIteration :one
INSERT INTO board_iterations (field_id, title, start_on, days, position)
VALUES ($1, $2, $3, $4, (SELECT coalesce(max(position), 0) + 1 FROM board_iterations WHERE field_id = $1)) RETURNING *;

-- name: ListBoardIterations :many
SELECT it.* FROM board_iterations it JOIN board_fields f ON f.id = it.field_id WHERE f.board_id = $1 ORDER BY it.field_id, it.start_on;

-- name: GetBoardIteration :one
SELECT it.* FROM board_iterations it JOIN board_fields f ON f.id = it.field_id WHERE f.board_id = $1 AND it.id = $2;

-- name: UpdateBoardIteration :one
UPDATE board_iterations SET title = $2, start_on = $3, days = $4 WHERE id = $1 RETURNING *;

-- name: SetBoardOptionLimit :execrows
UPDATE board_options SET item_limit = sqlc.narg(item_limit) WHERE field_id = sqlc.arg(field_id) AND id = sqlc.arg(id);

-- name: SetBoardIterationLimit :execrows
UPDATE board_iterations SET item_limit = sqlc.narg(item_limit) WHERE field_id = sqlc.arg(field_id) AND id = sqlc.arg(id);

-- name: DeleteBoardIteration :exec
DELETE FROM board_iterations WHERE id = $1;

-- ---- valores ----

-- name: ListBoardValues :many
SELECT v.* FROM board_values v JOIN board_items bi ON bi.id = v.item_id
WHERE bi.board_id = sqlc.arg(board_id) AND (sqlc.narg(solo)::uuid[] IS NULL OR bi.id = ANY(sqlc.narg(solo)::uuid[]));

-- name: UpsertBoardValue :exec
INSERT INTO board_values (item_id, field_id, text_value, number_value, date_value, option_id, iteration_id, updated_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (item_id, field_id) DO UPDATE SET text_value = EXCLUDED.text_value, number_value = EXCLUDED.number_value,
  date_value = EXCLUDED.date_value, option_id = EXCLUDED.option_id, iteration_id = EXCLUDED.iteration_id,
  updated_by = EXCLUDED.updated_by, updated_at = now();

-- name: DeleteBoardValue :exec
DELETE FROM board_values WHERE item_id = $1 AND field_id = $2;

-- ---- vistas ----

-- name: InsertBoardView :one
INSERT INTO board_views (board_id, name, layout, position, config)
VALUES ($1, $2, $3, (SELECT coalesce(max(position), 0) + 1 FROM board_views WHERE board_id = $1), $4) RETURNING *;

-- name: ListBoardViews :many
SELECT * FROM board_views WHERE board_id = $1 ORDER BY position, created_at;

-- name: UpdateBoardView :one
UPDATE board_views SET name = $3, layout = $4, config = $5 WHERE board_id = $1 AND id = $2 RETURNING *;

-- name: DeleteBoardView :exec
DELETE FROM board_views WHERE board_id = $1 AND id = $2;

-- ---- automatización ----

-- name: ListBoardRules :many
SELECT * FROM board_rules WHERE board_id = $1;

-- name: UpsertBoardRule :exec
INSERT INTO board_rules (board_id, trigger, field_id, option_id) VALUES ($1, $2, $3, $4)
ON CONFLICT (board_id, trigger) DO UPDATE SET field_id = EXCLUDED.field_id, option_id = EXCLUDED.option_id;

-- name: DeleteBoardRule :exec
DELETE FROM board_rules WHERE board_id = $1 AND trigger = $2;
