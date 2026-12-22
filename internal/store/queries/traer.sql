-- Traer una cuenta u organización entera (internal/migrate/cuenta.go, docs/diseno/traer-cuenta.md).

-- Los borradores anteriores de la persona: solo cuenta la última lista que pidió.
-- name: DeleteDraftAccountImports :exec
DELETE FROM account_imports WHERE requested_by = $1 AND state = 'draft';

-- name: CreateAccountImport :one
INSERT INTO account_imports (id, org_id, requested_by, provider, server, account, had_token, token_sealed, token_expires_at, truncated)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING *;

-- name: CreateAccountImportRepo :exec
INSERT INTO account_import_repos (id, batch_id, position, path, name, description, size_bytes, visibility, is_archived, is_fork, is_empty)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11);

-- name: GetAccountImport :one
SELECT * FROM account_imports WHERE id = $1;

-- name: ListMyAccountImports :many
SELECT * FROM account_imports WHERE requested_by = $1 ORDER BY created_at DESC LIMIT 10;

-- name: ListAccountImportRepos :many
SELECT * FROM account_import_repos WHERE batch_id = $1 ORDER BY position;

-- name: StartAccountImport :one
UPDATE account_imports SET state = 'running', visibility = $2, pieces = $3, include_closed = $4, token_expires_at = $5, detail = 'En cola',
  updated_at = now()
WHERE id = $1 AND state = 'draft' RETURNING *;

-- name: SelectAccountImportRepos :execrows
UPDATE account_import_repos SET selected = true, updated_at = now() WHERE batch_id = $1 AND id = ANY(sqlc.arg(ids)::uuid[]);

-- El que va en marcha y, si no hay, el siguiente elegido.
-- name: NextAccountImportRepo :one
SELECT * FROM account_import_repos WHERE batch_id = $1 AND selected AND state IN ('running', 'pending')
ORDER BY (state = 'running') DESC, position LIMIT 1;

-- Lo cancelado no lo revive el trabajo que iba en marcha.
-- name: SetAccountImportRepo :exec
UPDATE account_import_repos SET state = $2, migration_id = $3, error = $4, updated_at = now() WHERE id = $1 AND state <> 'canceled';

-- name: SetAccountImportDetail :exec
UPDATE account_imports SET detail = $2, updated_at = now() WHERE id = $1 AND state = 'running';

-- Termina la tanda (done o canceled) y suelta el token.
-- name: FinishAccountImport :execrows
UPDATE account_imports SET state = $2, detail = $3, token_sealed = NULL, token_expires_at = NULL, updated_at = now()
WHERE id = $1 AND state = 'running';

-- name: CancelAccountImportRepos :exec
UPDATE account_import_repos SET state = 'canceled', updated_at = now() WHERE batch_id = $1 AND selected AND state IN ('pending', 'running');

-- name: FailAccountImportRepos :exec
UPDATE account_import_repos SET state = 'failed', error = $2, updated_at = now()
WHERE batch_id = $1 AND selected AND state IN ('pending', 'running');

-- name: RetryAccountImportRepos :execrows
UPDATE account_import_repos SET state = 'pending', error = '', updated_at = now()
WHERE batch_id = $1 AND selected AND state IN ('failed', 'canceled');

-- name: ResumeAccountImport :one
UPDATE account_imports SET state = 'running', detail = 'En cola', token_sealed = $2, token_expires_at = $3, updated_at = now()
WHERE id = $1 AND state IN ('done', 'canceled') RETURNING *;

-- name: DeleteDraftAccountImport :execrows
DELETE FROM account_imports WHERE id = $1 AND state = 'draft';

-- name: PurgeAccountImportTokens :execrows
UPDATE account_imports SET token_sealed = NULL, token_expires_at = NULL WHERE token_sealed IS NOT NULL AND token_expires_at < now();

-- Las listas que nadie empezó no se guardan más de un día.
-- name: DeleteStaleDraftAccountImports :exec
DELETE FROM account_imports WHERE state = 'draft' AND created_at < now() - interval '1 day';

-- La migración que ya se pidió para un repositorio de la tanda, si el trabajo cayó antes de anotarla.
-- name: FindMigrationSince :one
SELECT * FROM migrations WHERE org_id = $1 AND slug = $2 AND source = $3 AND requested_by = $4 AND created_at >= sqlc.arg(since)
ORDER BY created_at DESC LIMIT 1;

-- name: ListTakenProjectSlugs :many
SELECT slug FROM projects WHERE org_id = $1 AND slug = ANY(sqlc.arg(slugs)::text[]);
