-- Discusiones traídas de otro sistema (internal/migrate, docs/diseno/traer-discusiones.md). Se guardan con las fechas de origen.

-- name: GetDiscussionImport :one
SELECT i.discussion_id, i.created_migration, i.migration_id, i.comments, i.omitted, d.number
FROM discussion_imports i LEFT JOIN discussions d ON d.id = i.discussion_id
WHERE i.project_id = $1 AND i.source = $2 AND i.source_number = $3;

-- name: InsertDiscussionImport :exec
INSERT INTO discussion_imports (project_id, source, source_number, discussion_id, created_migration, migration_id, imported_by)
VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: FinishDiscussionImport :exec
UPDATE discussion_imports SET migration_id = $4, comments = $5, omitted = $6, imported_at = now(), imported_by = $7
WHERE project_id = $1 AND source = $2 AND source_number = $3;

-- name: ListDiscussionImportComments :many
SELECT source_comment_id, comment_id FROM discussion_import_comments WHERE project_id = $1 AND source = $2 AND source_number = $3;

-- name: InsertDiscussionImportComment :exec
INSERT INTO discussion_import_comments (project_id, source, source_number, source_comment_id, comment_id)
VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING;

-- name: InsertImportedDiscussion :one
INSERT INTO discussions (project_id, number, category_id, title, author_name, state, locked, created_at, last_activity_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING *;

-- Sin thread_id es la raíz de un hilo; con él, una respuesta.
-- name: InsertImportedReply :one
INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, thread_id, author_kind, author_name, body, created_at)
VALUES ($1, 'discussion', $2, 'comment', $3, 'system', $4, $5, $6) RETURNING id;

-- No pisa una respuesta que aquí ya se marcó.
-- name: SetImportedDiscussionAnswer :exec
UPDATE discussions SET answer_comment_id = $3 WHERE project_id = $1 AND number = $2 AND answer_comment_id IS NULL;

-- name: SetImportedDiscussionActivity :exec
UPDATE discussions SET last_activity_at = $3 WHERE project_id = $1 AND number = $2 AND last_activity_at < $3;

-- Los textos traídos de una discusión, para copiar lo que enlazan (internal/migrate/copiar.go).
-- name: ListImportedDiscussionTexts :many
SELECT id, body FROM conv_comments WHERE project_id = $1 AND subject_kind = 'discussion' AND subject_key = $2 AND author_kind = 'system'
ORDER BY created_at, id;
