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

-- name: ListImportedCommentRefs :many
SELECT source_comment_id, source_number, comment_id FROM issue_import_comments
WHERE project_id = sqlc.arg(project_id) AND source = sqlc.arg(source) AND source_comment_id = ANY(sqlc.arg(ids)::bigint[]);

-- Bloquear o estimar marcan la hora de ahora: un issue recién importado conserva la de su origen.
-- name: SetImportedUpdatedAt :exec
UPDATE issues SET updated_at = $3 WHERE project_id = $1 AND number = $2;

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
WHERE c.project_id = sqlc.arg(project_id) AND c.author_kind = 'system' AND c.deleted_at IS NULL AND (position(E'\\#' IN c.body) > 0
  OR (sqlc.arg(link)::text <> '' AND position(sqlc.arg(link)::text IN lower(c.body)) > 0)) AND (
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

-- Por tandas (internal/issues/importar_tanda.go y internal/issueimport/tandas.go): lo mismo que las de arriba con muchas filas
-- en una sentencia. Las filas van en `rows` (JSON) y los disparadores y la seguridad por filas actúan en cada una.

-- Lo que entra de golpe en una transacción no mantiene el texto de búsqueda fila a fila: se apaga para esa transacción y al
-- final se llenan de una vez los issues nuevos (migración 20261251000150). Sin la segunda, no se encontrarían.
-- name: DeferIssueSearch :exec
SELECT set_config('jighub.busqueda', 'diferida', true);

-- name: FillIssueSearch :exec
SELECT jighub_issue_search_llenar(sqlc.arg(issue_ids)::uuid[]), set_config('jighub.busqueda', '', true);

-- name: ListKnownImports :many
SELECT source_number FROM issue_imports WHERE project_id = $1 AND source = $2 AND source_number = ANY(sqlc.arg(numbers)::int[]);

-- Aparta `count` números seguidos y devuelve el último; como NextProjectNumber, sin filas si entra un archivo de issues.
-- name: NextProjectNumbers :one
INSERT INTO project_numbers (project_id, last_number)
SELECT sqlc.arg(project_id)::uuid, sqlc.arg(count)::int
WHERE NOT EXISTS (SELECT 1 FROM issue_file_imports f WHERE f.project_id = sqlc.arg(project_id)::uuid AND f.state = 'confirmed')
ON CONFLICT (project_id) DO UPDATE SET last_number = project_numbers.last_number + sqlc.arg(count)::int
RETURNING last_number;

-- El issue entra ya con su tipo, estimación, fecha límite, bloqueo y la hora de su último comentario.
-- name: InsertImportedIssues :many
INSERT INTO issues (project_id, number, title, kind, state, close_reason, author_kind, author_name, milestone_id, created_at,
                    updated_at, closed_at, closed_by, status, locked, lock_reason, type_id, estimate, due_on, due_quiet)
SELECT sqlc.arg(project_id)::uuid, r.number, r.title, r.kind, r.state, r.close_reason, 'system', r.author_name, r.milestone_id, r.created_at,
       GREATEST(r.updated_at, r.last_comment),
       r.closed_at, r.closed_by, r.status, r.locked, r.lock_reason,
       (SELECT t.id FROM issue_types t JOIN projects p ON p.org_id = t.org_id WHERE t.id = r.type_id AND p.id = sqlc.arg(project_id)::uuid),
       r.estimate, r.due_on, r.due_quiet
FROM jsonb_to_recordset(sqlc.arg(rows)::jsonb) AS r(number int, title text, kind text, state text, close_reason text, author_name text,
     milestone_id uuid, created_at timestamptz, updated_at timestamptz, last_comment timestamptz, closed_at timestamptz, closed_by text,
     status text, locked boolean, lock_reason text, type_id uuid, estimate int, due_on date, due_quiet date)
RETURNING id, number;

-- name: EnsureIssueDescriptions :many
INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body)
SELECT sqlc.arg(project_id)::uuid, 'issue', k.key, 'description', 'system', '', '' FROM unnest(sqlc.arg(keys)::text[]) AS k(key)
ON CONFLICT (project_id, subject_kind, subject_key) WHERE role = 'description' DO UPDATE SET project_id = EXCLUDED.project_id
RETURNING id, subject_key;

-- name: SetImportedDescriptions :exec
UPDATE conv_comments c SET body = r.body, author_kind = 'system', author_name = r.author_name, created_at = r.created_at
FROM jsonb_to_recordset(sqlc.arg(rows)::jsonb) AS r(id uuid, body text, author_name text, created_at timestamptz)
WHERE c.id = r.id AND c.role = 'description' AND c.body = '';

-- name: InsertIssueImports :exec
INSERT INTO issue_imports (project_id, source, source_number, issue_number, source_updated_at, imported_by, pending)
SELECT sqlc.arg(project_id)::uuid, sqlc.arg(source)::text, r.source_number, r.issue_number, r.source_updated_at, r.imported_by, r.pending
FROM jsonb_to_recordset(sqlc.arg(rows)::jsonb) AS r(source_number int, issue_number int, source_updated_at timestamptz, imported_by text, pending boolean);

-- name: InsertImportedEvents :exec
INSERT INTO conv_events (project_id, subject_kind, subject_key, kind, actor_kind, actor_name, data, created_at)
SELECT sqlc.arg(project_id)::uuid, 'issue', r.subject_key, r.kind, 'system', r.actor_name, r.data, r.created_at
FROM jsonb_to_recordset(sqlc.arg(rows)::jsonb) AS r(subject_key text, kind text, actor_name text, data jsonb, created_at timestamptz);

-- name: ApplyImportedLabels :exec
INSERT INTO label_applications (label_id, project_id, subject_kind, subject_key, applied_by)
SELECT r.label_id, sqlc.arg(project_id)::uuid, 'issue', r.subject_key, r.applied_by
FROM jsonb_to_recordset(sqlc.arg(rows)::jsonb) AS r(label_id uuid, subject_key text, applied_by text)
ON CONFLICT DO NOTHING;

-- name: AssignImportedIssues :exec
INSERT INTO issue_assignees (issue_id, name, kind, user_id, assigned_by)
SELECT r.issue_id, r.name, r.kind, r.user_id, r.assigned_by
FROM jsonb_to_recordset(sqlc.arg(rows)::jsonb) AS r(issue_id uuid, name text, kind text, user_id uuid, assigned_by text)
ON CONFLICT DO NOTHING;

-- name: InsertImportedComments :exec
INSERT INTO conv_comments (id, project_id, subject_kind, subject_key, role, author_kind, author_name, body, created_at)
SELECT r.id, sqlc.arg(project_id)::uuid, 'issue', r.subject_key, 'comment', 'system', r.author_name, r.body, r.created_at
FROM jsonb_to_recordset(sqlc.arg(rows)::jsonb) AS r(id uuid, subject_key text, author_name text, body text, created_at timestamptz);

-- name: InsertIssueImportComments :exec
INSERT INTO issue_import_comments (project_id, source, source_number, source_comment_id, comment_id)
SELECT sqlc.arg(project_id)::uuid, sqlc.arg(source)::text, r.source_number, r.source_comment_id, r.comment_id
FROM jsonb_to_recordset(sqlc.arg(rows)::jsonb) AS r(source_number int, source_comment_id bigint, comment_id uuid)
ON CONFLICT DO NOTHING;

-- name: SettleIssueImports :exec
UPDATE issue_imports SET pending = false WHERE project_id = $1 AND source = $2 AND source_number = ANY(sqlc.arg(numbers)::int[]);

-- Los que están aquí y no se transfirieron (como ImportStateOf), con su número de aquí.
-- name: ListImportedHere :many
SELECT i.source_number, i.issue_number FROM issue_imports i
WHERE i.project_id = sqlc.arg(project_id) AND i.source = sqlc.arg(source) AND i.source_number = ANY(sqlc.arg(numbers)::int[])
  AND NOT EXISTS (SELECT 1 FROM issue_transfers t JOIN projects p ON p.id = t.to_project_id
      WHERE t.from_project_id = i.project_id AND t.from_number = i.issue_number);

-- name: ListPullImportTxs :many
SELECT source_number, tx, proposal FROM pull_imports WHERE project_id = $1 AND source = $2 AND source_number = ANY(sqlc.arg(numbers)::int[]);

-- name: ListImportedTextsOfIssues :many
SELECT subject_key, id, body FROM conv_comments
WHERE project_id = $1 AND subject_kind = 'issue' AND subject_key = ANY(sqlc.arg(keys)::text[]) AND author_kind = 'system' AND deleted_at IS NULL
ORDER BY subject_key, created_at, id;

-- name: SetImportedTexts :exec
UPDATE conv_comments c SET body = r.body
FROM jsonb_to_recordset(sqlc.arg(rows)::jsonb) AS r(id uuid, old_body text, body text)
WHERE c.id = r.id AND c.author_kind = 'system' AND c.deleted_at IS NULL AND c.body = r.old_body;

-- name: SetImportedMilestoneDates :exec
-- Un hito recién traído lleva las fechas de su origen. El cierre, solo si está cerrado.
UPDATE milestones SET created_at = COALESCE(sqlc.narg(created_at), created_at),
       closed_at = CASE WHEN state = 'closed' THEN COALESCE(sqlc.narg(closed_at), closed_at) END
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id);
