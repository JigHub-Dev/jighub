-- Gasto de tokens de los agentes (migración 20261231625000_gasto_de_tokens.sql, internal/api/gasto.go).

-- name: UpsertTokenUsage :exec
-- Un envío entero de una vez. Repetir una clave reemplaza sus cifras, no las suma. Con only_up, una cifra menor que la
-- anotada (o un día anterior) no la reemplaza: la comprobación va en la misma sentencia y vale con envíos a la vez.
INSERT INTO agent_token_usage (project_id, account_id, key, day, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, change_tx, proposal, task)
SELECT sqlc.arg(project_id)::uuid, sqlc.arg(account_id)::uuid, r.key, r.day, r.model, r.input_tokens, r.output_tokens, r.cache_read_tokens, r.cache_write_tokens, r.change_tx, r.proposal, r.task
FROM jsonb_to_recordset(sqlc.arg(rows)::jsonb) AS r(key text, day date, model text, input_tokens bigint, output_tokens bigint, cache_read_tokens bigint, cache_write_tokens bigint, change_tx bigint, proposal integer, task text)
ON CONFLICT (project_id, account_id, key) DO UPDATE SET
    day = excluded.day, model = excluded.model, input_tokens = excluded.input_tokens, output_tokens = excluded.output_tokens,
    cache_read_tokens = excluded.cache_read_tokens, cache_write_tokens = excluded.cache_write_tokens,
    change_tx = excluded.change_tx, proposal = excluded.proposal, task = excluded.task, updated_at = now()
WHERE NOT sqlc.arg(only_up)::boolean OR (excluded.day >= agent_token_usage.day
    AND excluded.input_tokens + excluded.output_tokens + excluded.cache_read_tokens + excluded.cache_write_tokens
    >= agent_token_usage.input_tokens + agent_token_usage.output_tokens + agent_token_usage.cache_read_tokens + agent_token_usage.cache_write_tokens);

-- name: TokenUsageLowered :one
-- Cuántas claves de un envío dejarían menos de lo ya anotado (menos tokens, o un día anterior que sale del periodo).
SELECT count(*)::bigint FROM agent_token_usage t
JOIN jsonb_to_recordset(sqlc.arg(rows)::jsonb) AS r(key text, day date, input_tokens bigint, output_tokens bigint, cache_read_tokens bigint, cache_write_tokens bigint) ON r.key = t.key
WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.account_id = sqlc.arg(account_id)::uuid
  AND (r.day < t.day OR r.input_tokens + r.output_tokens + r.cache_read_tokens + r.cache_write_tokens
    < t.input_tokens + t.output_tokens + t.cache_read_tokens + t.cache_write_tokens);

-- name: DeleteTokenUsage :execrows
-- Lo de quien pide: lo que envió esa cuenta y lo que enviaron los agentes de los que responde. Con key vacía, todo en el proyecto.
DELETE FROM agent_token_usage t
WHERE t.project_id = sqlc.arg(project_id)::uuid
  AND (t.account_id = sqlc.arg(account_id)::uuid
       OR t.account_id IN (SELECT u.id FROM users u WHERE u.responsible_user_id = sqlc.arg(account_id)::uuid))
  AND (sqlc.arg(key)::text = '' OR t.key = sqlc.arg(key)::text);

-- name: TokenUsageSummary :many
SELECT u.handle, u.kind, t.model,
    sum(t.input_tokens)::bigint AS input_tokens, sum(t.output_tokens)::bigint AS output_tokens,
    sum(t.cache_read_tokens)::bigint AS cache_read_tokens, sum(t.cache_write_tokens)::bigint AS cache_write_tokens
FROM agent_token_usage t JOIN users u ON u.id = t.account_id
WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.day >= sqlc.arg(since)::date AND t.day <= sqlc.arg(until)::date
GROUP BY u.handle, u.kind, t.model
ORDER BY sum(t.input_tokens + t.output_tokens + t.cache_read_tokens + t.cache_write_tokens) DESC, u.handle, t.model
LIMIT 500;

-- name: TokenUsageOfChange :many
SELECT u.handle, u.kind, t.model,
    sum(t.input_tokens)::bigint AS input_tokens, sum(t.output_tokens)::bigint AS output_tokens,
    sum(t.cache_read_tokens)::bigint AS cache_read_tokens, sum(t.cache_write_tokens)::bigint AS cache_write_tokens
FROM agent_token_usage t JOIN users u ON u.id = t.account_id
WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.change_tx = sqlc.arg(change_tx)::bigint
GROUP BY u.handle, u.kind, t.model
ORDER BY u.handle, t.model
LIMIT 100;

-- name: TokenUsageTotals :one
SELECT coalesce(sum(input_tokens), 0)::bigint AS input_tokens, coalesce(sum(output_tokens), 0)::bigint AS output_tokens,
    coalesce(sum(cache_read_tokens), 0)::bigint AS cache_read_tokens, coalesce(sum(cache_write_tokens), 0)::bigint AS cache_write_tokens
FROM agent_token_usage
WHERE project_id = sqlc.arg(project_id)::uuid AND day >= sqlc.arg(since)::date AND day <= sqlc.arg(until)::date;

-- name: GetUsageBadge :one
SELECT days FROM project_usage_badge WHERE project_id = $1;

-- name: SetUsageBadge :exec
INSERT INTO project_usage_badge (project_id, days) VALUES (sqlc.arg(project_id), sqlc.arg(days))
ON CONFLICT (project_id) DO UPDATE SET days = excluded.days, enabled_at = now();

-- name: DeleteUsageBadge :execrows
DELETE FROM project_usage_badge WHERE project_id = $1;

-- name: TokenUsageByChange :many
-- Lo declarado en un periodo, sumado por quien lo envió, modelo y @N (0: sin @N). entered: el @N es un cambio que entró en
-- principal; reverted: y hay una reversión suya (docs/diseno/ESTADISTICAS.md «Cuánto rinde»).
SELECT u.handle, u.kind, t.model, coalesce(t.change_tx, 0)::bigint AS change_tx,
    sum(t.input_tokens + t.output_tokens + t.cache_read_tokens + t.cache_write_tokens)::bigint AS tokens,
    coalesce(bool_or(l.tx IS NOT NULL), false)::boolean AS entered,
    coalesce(bool_or(EXISTS (SELECT 1 FROM trunk_index r WHERE r.project_id = t.project_id AND r.kind = 'revert' AND r.of_tx = l.tx)), false)::boolean AS reverted
FROM agent_token_usage t
JOIN users u ON u.id = t.account_id
LEFT JOIN trunk_index l ON l.project_id = t.project_id AND l.tx = t.change_tx AND l.kind = 'land'
WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.day >= sqlc.arg(since)::date AND t.day <= sqlc.arg(until)::date
GROUP BY u.handle, u.kind, t.model, t.change_tx
ORDER BY t.change_tx DESC NULLS FIRST, u.handle, t.model
LIMIT sqlc.arg(tope)::int;
