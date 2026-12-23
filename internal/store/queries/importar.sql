-- Importación de issues desde otro sistema (internal/issues/importar.go). Guarda las fechas de origen.

-- name: GetIssueImport :one
SELECT * FROM issue_imports WHERE project_id = $1 AND source = $2 AND source_number = $3;

-- name: InsertIssueImport :exec
INSERT INTO issue_imports (project_id, source, source_number, issue_number, source_updated_at, imported_by, pending)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: TouchIssueImport :exec
UPDATE issue_imports SET source_updated_at = $4, imported_at = now(), imported_by = $5, pending = pending OR $6
WHERE project_id = $1 AND source = $2 AND source_number = $3;

-- Ya no le falta nada por traer.
-- name: SettleIssueImport :exec
UPDATE issue_imports SET pending = false WHERE project_id = $1 AND source = $2 AND source_number = $3;

-- name: ListImportedCommentIDs :many
SELECT source_comment_id FROM issue_import_comments WHERE project_id = $1 AND source = $2 AND source_number = $3;

-- name: InsertIssueImportComment :exec
INSERT INTO issue_import_comments (project_id, source, source_number, source_comment_id, comment_id)
VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING;

-- name: InsertIssueImported :one
INSERT INTO issues (project_id, number, title, kind, state, close_reason, author_kind, author_name, milestone_id, created_at, updated_at, closed_at, closed_by, status)
VALUES ($1, $2, $3, $12, $4, $5, 'system', $6, $7, $8, $9, $10, $11, $13) RETURNING *;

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

-- Las imágenes del origen se copian después de guardar (internal/issueimport/imagenes.go): solo en textos importados.
-- name: ListImportedIssueTexts :many
SELECT id, body FROM conv_comments WHERE project_id = $1 AND subject_kind = 'issue' AND subject_key = $2 AND author_kind = 'system' AND deleted_at IS NULL
ORDER BY created_at, id;

-- Los de la conversación de un pull request que quedó colgado de un @N (internal/migrate/copiar.go).
-- name: ListImportedLandTexts :many
SELECT id, body FROM conv_comments WHERE project_id = $1 AND subject_kind = 'land' AND subject_key = $2 AND author_kind = 'system' AND deleted_at IS NULL
ORDER BY created_at, id;

-- Los textos importados de un origen que aún llevan `\#`: issues (y pull requests que quedaron como issue), la
-- conversación de los cambios de sus pull requests y sus discusiones (internal/migrate/referencias.go).
-- name: ListImportedTextsWithRefs :many
SELECT c.id, c.body FROM conv_comments c
WHERE c.project_id = sqlc.arg(project_id) AND c.author_kind = 'system' AND c.deleted_at IS NULL AND position(E'\\#' IN c.body) > 0 AND (
  (c.subject_kind = 'issue' AND EXISTS (SELECT 1 FROM issue_imports i WHERE i.project_id = c.project_id
     AND i.source IN (sqlc.arg(source)::text, sqlc.arg(pull_source)::text) AND i.issue_number::text = c.subject_key))
  OR (c.subject_kind = 'land' AND EXISTS (SELECT 1 FROM pull_imports p WHERE p.project_id = c.project_id
     AND p.source = sqlc.arg(source)::text AND p.tx::text = c.subject_key))
  OR (c.subject_kind = 'discussion' AND EXISTS (SELECT 1 FROM discussion_imports di JOIN discussions d ON d.id = di.discussion_id
     WHERE di.project_id = c.project_id AND di.source = sqlc.arg(source)::text AND d.number::text = c.subject_key)))
ORDER BY c.created_at, c.id LIMIT 20000;

-- name: SetImportedText :execrows
UPDATE conv_comments SET body = sqlc.arg(body) WHERE id = sqlc.arg(id) AND author_kind = 'system' AND deleted_at IS NULL AND body = sqlc.arg(old_body);

-- Un issue importado que en el origen se cerró como duplicado de otro que también entró (internal/issues/importar_relaciones.go).
-- name: SetImportedDuplicate :execrows
UPDATE issues SET close_reason = 'duplicate', duplicate_of = sqlc.arg(duplicate_of)
WHERE project_id = sqlc.arg(project_id) AND number = sqlc.arg(number) AND state = 'closed' AND close_reason = 'not_planned';

-- name: InsertEventAt :exec
INSERT INTO conv_events (project_id, subject_kind, subject_key, kind, actor_kind, actor_name, data, created_at)
VALUES ($1, $2, $3, $4, 'system', $5, $6, $7);
