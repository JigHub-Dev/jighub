-- Importación de issues desde otro sistema (internal/issues/importar.go). Guarda las fechas de origen.

-- name: GetIssueImport :one
SELECT * FROM issue_imports WHERE project_id = $1 AND source = $2 AND source_number = $3;

-- name: InsertIssueImport :exec
INSERT INTO issue_imports (project_id, source, source_number, issue_number, source_updated_at, imported_by)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: TouchIssueImport :exec
UPDATE issue_imports SET source_updated_at = $4, imported_at = now(), imported_by = $5
WHERE project_id = $1 AND source = $2 AND source_number = $3;

-- name: ListImportedCommentIDs :many
SELECT source_comment_id FROM issue_import_comments WHERE project_id = $1 AND source = $2 AND source_number = $3;

-- name: InsertIssueImportComment :exec
INSERT INTO issue_import_comments (project_id, source, source_number, source_comment_id, comment_id)
VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING;

-- name: InsertIssueImported :one
INSERT INTO issues (project_id, number, title, kind, state, close_reason, author_kind, author_name, milestone_id, created_at, updated_at, closed_at, closed_by)
VALUES ($1, $2, $3, 'issue', $4, $5, 'system', $6, $7, $8, $9, $10, $11) RETURNING *;

-- name: SetIssueImportedState :one
UPDATE issues SET state = $3, close_reason = $4, closed_at = $5, closed_by = $6, closed_by_tx = NULL, duplicate_of = NULL,
  status = CASE WHEN $3 = 'open' THEN 'todo' ELSE status END, updated_at = GREATEST(updated_at, $7)
WHERE project_id = $1 AND number = $2 RETURNING *;

-- name: TouchIssueUpTo :exec
UPDATE issues SET updated_at = GREATEST(updated_at, $3) WHERE project_id = $1 AND number = $2;

-- name: SetImportedDescription :exec
UPDATE conv_comments SET body = $2, author_kind = 'system', author_name = $3, created_at = $4
WHERE id = $1 AND role = 'description';

-- name: InsertImportedComment :one
INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body, created_at)
VALUES ($1, 'issue', $2, 'comment', 'system', $3, $4, $5) RETURNING *;

-- name: InsertEventAt :exec
INSERT INTO conv_events (project_id, subject_kind, subject_key, kind, actor_kind, actor_name, data, created_at)
VALUES ($1, $2, $3, $4, 'system', $5, $6, $7);
