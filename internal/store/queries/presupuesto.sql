-- Presupuesto de tokens (migración 20261231627500_presupuesto_de_tokens.sql, internal/presupuesto).

-- name: ListTokenBudgets :many
-- El del proyecto primero; después, los de cada agente.
SELECT b.*, coalesce(u.handle, '')::text AS handle
FROM token_budgets b LEFT JOIN users u ON u.id = b.account_id
WHERE b.project_id = sqlc.arg(project_id)::uuid
ORDER BY (b.account_id IS NOT NULL), u.handle
LIMIT 500;

-- name: GetTokenBudget :one
SELECT * FROM token_budgets WHERE id = sqlc.arg(id)::uuid AND project_id = sqlc.arg(project_id)::uuid;

-- name: PutTokenBudget :one
-- Cambiar un presupuesto no levanta su freno.
INSERT INTO token_budgets (project_id, account_id, period, tokens, warn_percent, set_by, since)
VALUES (sqlc.arg(project_id)::uuid, sqlc.narg(account_id)::uuid, sqlc.arg(period)::text, sqlc.arg(tokens)::bigint,
    sqlc.arg(warn_percent)::integer, sqlc.arg(set_by)::uuid, sqlc.arg(now)::timestamptz)
ON CONFLICT (project_id, account_id) DO UPDATE SET
    floor_period = CASE WHEN token_budgets.period = excluded.period THEN token_budgets.floor_period END,
    floor_tokens = CASE WHEN token_budgets.period = excluded.period THEN token_budgets.floor_tokens ELSE 0 END,
    period = excluded.period, tokens = excluded.tokens, warn_percent = excluded.warn_percent, set_by = excluded.set_by, updated_at = excluded.since
RETURNING *;

-- name: DeleteTokenBudget :execrows
DELETE FROM token_budgets WHERE id = sqlc.arg(id)::uuid AND project_id = sqlc.arg(project_id)::uuid;

-- name: TokenBudgetUsed :one
-- Lo anotado en [since, until): todo el proyecto, o solo lo que envió una cuenta.
SELECT coalesce(sum(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens), 0)::bigint
FROM agent_token_usage
WHERE project_id = sqlc.arg(project_id)::uuid AND day >= sqlc.arg(since)::date AND day < sqlc.arg(until)::date
  AND (sqlc.narg(account_id)::uuid IS NULL OR account_id = sqlc.narg(account_id)::uuid);

-- name: StopTokenBudget :execrows
-- Una fila solo la primera vez: así se avisa una vez.
UPDATE token_budgets SET stopped_at = sqlc.arg(now)::timestamptz, stopped_period = period,
    stopped_used = sqlc.arg(used)::bigint, stopped_limit = tokens
WHERE id = sqlc.arg(id)::uuid AND stopped_at IS NULL;

-- name: LiftTokenBudget :execrows
UPDATE token_budgets SET stopped_at = NULL, since = sqlc.arg(now)::timestamptz,
    floor_period = sqlc.narg(floor_period)::date, floor_tokens = sqlc.arg(floor_tokens)::bigint
WHERE id = sqlc.arg(id)::uuid AND project_id = sqlc.arg(project_id)::uuid AND stopped_at IS NOT NULL;

-- name: StoppedTokenBudgets :many
-- Los frenos puestos que alcanzan a un agente: el del proyecto y el suyo. Sin account_id, solo el del proyecto.
SELECT b.*, p.slug AS project_slug
FROM token_budgets b JOIN projects p ON p.id = b.project_id
WHERE b.project_id = sqlc.arg(project_id)::uuid AND b.stopped_at IS NOT NULL
  AND (b.account_id IS NULL OR b.account_id = sqlc.narg(account_id)::uuid)
ORDER BY (b.account_id IS NOT NULL);
