-- Migración completa desde otro sistema (internal/migrate, docs/MIGRACION.md).

-- name: CreateMigration :one
INSERT INTO migrations (id, org_id, project_id, requested_by, provider, source, repo, pieces, include_closed, target, slug, name, description,
                        visibility, branch, token_sealed, token_expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17)
RETURNING *;

-- name: GetMigration :one
SELECT * FROM migrations WHERE id = $1;

-- La más reciente de un proyecto (API: `latest`).
-- name: LatestProjectMigration :one
SELECT * FROM migrations WHERE project_id = $1 ORDER BY created_at DESC LIMIT 1;

-- ¿Tiene esa persona alguna viva, sea la que sea? Una «en marcha» que no se mueve desde `since` se da por abandonada.
-- name: HasLiveMigration :one
SELECT EXISTS (SELECT 1 FROM migrations
  WHERE requested_by = $1 AND (state IN ('queued', 'waiting') OR (state = 'running' AND updated_at > sqlc.arg(since))));

-- Marca la migración en marcha; attempts suma 1 solo en el primer paso de cada intento de la cola.
-- name: SetMigrationRunning :one
UPDATE migrations SET state = 'running', attempts = attempts + $2, wait_until = NULL, updated_at = now()
WHERE id = $1 AND state IN ('queued', 'running', 'waiting') RETURNING *;

-- name: SetMigrationDetail :exec
UPDATE migrations SET detail = $2, requests = $3, updated_at = now() WHERE id = $1;

-- name: SetMigrationWaiting :exec
UPDATE migrations SET state = 'waiting', detail = $2, wait_until = $3, updated_at = now()
WHERE id = $1 AND state IN ('queued', 'running', 'waiting');

-- Termina la migración (done, failed o canceled) y suelta el token cifrado.
-- name: FinishMigration :one
UPDATE migrations SET state = $2, detail = $3, error_code = $4, error = $5, finished_at = now(), updated_at = now(), wait_until = NULL,
  token_sealed = NULL, token_expires_at = NULL
WHERE id = $1 AND state IN ('queued', 'running', 'waiting') RETURNING *;

-- Reanudar una fallida: vuelve a la cola donde se quedó, con un token nuevo si hace falta.
-- name: RequeueMigration :one
UPDATE migrations SET state = 'queued', detail = 'En cola', error = '', error_code = '', finished_at = NULL, cancel_requested = false,
  wait_until = NULL, token_sealed = $2, token_expires_at = $3, updated_at = now()
WHERE id = $1 AND state = 'failed' RETURNING *;

-- name: RequestMigrationCancel :execrows
UPDATE migrations SET cancel_requested = true, updated_at = now() WHERE id = $1 AND state IN ('queued', 'running', 'waiting');

-- name: PurgeMigrationTokens :execrows
UPDATE migrations SET token_sealed = NULL, token_expires_at = NULL WHERE token_sealed IS NOT NULL AND token_expires_at < now();

-- Bitácora visible; se conservan las últimas 200 líneas.
-- name: AppendMigrationLog :exec
UPDATE migrations SET updated_at = now(),
    log = CASE WHEN jsonb_array_length(log) >= 200 THEN (log - 0) || sqlc.arg(line)::jsonb ELSE log || sqlc.arg(line)::jsonb END
WHERE id = sqlc.arg(id);

-- name: EnsureMigrationStep :exec
INSERT INTO migration_steps (migration_id, piece, position) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: ListMigrationSteps :many
SELECT * FROM migration_steps WHERE migration_id = $1 ORDER BY position;

-- name: GetMigrationStep :one
SELECT * FROM migration_steps WHERE migration_id = $1 AND piece = $2;

-- name: StartMigrationStep :exec
UPDATE migration_steps SET state = 'running', started_at = COALESCE(started_at, now()), finished_at = NULL, error = '', updated_at = now()
WHERE migration_id = $1 AND piece = $2;

-- name: SetMigrationStepProgress :exec
UPDATE migration_steps SET total = $3, created = $4, existing = $5, unlinked = $6, failed = $7, detail = $8, updated_at = now()
WHERE migration_id = $1 AND piece = $2;

-- name: SetMigrationStepState :exec
UPDATE migration_steps SET state = $3, detail = $4, error = $5,
  finished_at = CASE WHEN $3 IN ('done', 'failed', 'skipped') THEN now() ELSE NULL END, updated_at = now()
WHERE migration_id = $1 AND piece = $2;

-- name: AddMigrationNote :exec
INSERT INTO migration_notes (migration_id, piece, ref, message, body, url) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (migration_id, piece, ref) DO UPDATE SET message = EXCLUDED.message, body = EXCLUDED.body, url = EXCLUDED.url;

-- name: ListMigrationNotes :many
SELECT * FROM migration_notes WHERE migration_id = $1 ORDER BY created_at, ref LIMIT $2;

-- name: CountMigrationNotes :many
SELECT piece, count(*)::integer AS n FROM migration_notes WHERE migration_id = $1 GROUP BY piece;

-- Pull requests unidos que cuelgan de un @N.
-- name: GetPullImport :one
SELECT * FROM pull_imports WHERE project_id = $1 AND source = $2 AND source_number = $3;

-- name: InsertPullImport :exec
INSERT INTO pull_imports (project_id, source, source_number, tx, title, source_updated_at, imported_by) VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT DO NOTHING;

-- name: InsertOpenPullImport :exec
-- El abierto que entró como propuesta: no cuelga de ningún @N (tx 0).
INSERT INTO pull_imports (project_id, source, source_number, tx, proposal, title, source_updated_at, imported_by)
VALUES ($1, $2, $3, 0, sqlc.arg(proposal)::integer, $4, $5, $6);

-- name: TouchPullImport :exec
UPDATE pull_imports SET source_updated_at = $4, imported_at = now(), imported_by = $5 WHERE project_id = $1 AND source = $2 AND source_number = $3;

-- name: ListPullImportedComments :many
SELECT kind, source_comment_id, comment_id FROM pull_import_comments WHERE project_id = $1 AND source = $2 AND source_number = $3;

-- name: InsertPullImportComment :exec
INSERT INTO pull_import_comments (project_id, source, source_number, kind, source_comment_id, comment_id) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT DO NOTHING;

-- name: PullImportsOfLand :many
SELECT * FROM pull_imports WHERE project_id = $1 AND tx = $2 ORDER BY source_number;

-- Comentario importado de un pull request que responde a otro o va anclado a una línea del cambio.
-- name: InsertImportedPullComment :one
INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body, created_at,
                           thread_id, anchor_tx, anchor_path, anchor_side, anchor_line, anchor_start, anchor_ctx)
VALUES (sqlc.arg(project_id), 'land', sqlc.arg(subject_key), 'comment', 'system', sqlc.arg(author_name), sqlc.arg(body), sqlc.arg(created_at),
        sqlc.narg(thread_id), sqlc.narg(anchor_tx), sqlc.narg(anchor_path), sqlc.narg(anchor_side), sqlc.narg(anchor_line), sqlc.narg(anchor_start), sqlc.narg(anchor_ctx))
RETURNING id;

-- Comentario con la fecha de origen sobre cualquier sujeto de conversación (InsertImportedComment es solo de issues).
-- name: InsertImportedConvComment :one
INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body, created_at)
VALUES ($1, $2, $3, 'comment', 'system', $4, $5, $6) RETURNING *;
