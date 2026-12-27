-- Cuánto de lo de cada agente sigue en pie (internal/estadisticas/pie.go). Quién puede verlo (miembros) lo comprueba quien llama.
-- Un perfil oculto no se nombra.

-- name: PieCambios :many
-- Los lands desde `since` cuya cuenta autora es un agente, los más nuevos primero.
SELECT t.tx, t.landed_at, u.handle::text AS agente, coalesce(g.tokens, 0)::bigint AS tokens FROM trunk_index t
JOIN change_authors a ON a.project_id = t.project_id AND a.tx = t.tx
JOIN users u ON u.id = a.author_id AND u.kind = 'agent'
LEFT JOIN users r ON r.id = u.responsible_user_id
LEFT JOIN (
    SELECT change_tx, account_id, sum(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens) AS tokens
    FROM agent_token_usage WHERE agent_token_usage.project_id = sqlc.arg(project_id)::uuid AND change_tx IS NOT NULL
    GROUP BY change_tx, account_id
) g ON g.change_tx = t.tx AND g.account_id = u.id
WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.kind = 'land' AND t.landed_at >= sqlc.arg(since)::timestamptz
  AND NOT coalesce(r.profile_hidden, u.profile_hidden)
ORDER BY t.tx DESC
LIMIT sqlc.arg(tope)::int;

-- name: PieVueltas :many
-- Las reversiones que deshacen algo desde el @N `desde` (las mismas que RevertsFrom), con cuándo entró cada una, la más nueva
-- primero.
SELECT v.tx::bigint AS tx, v.of_tx::bigint AS of_tx, i.landed_at
FROM (
    SELECT t.tx, t.of_tx FROM trunk_index t
    WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.kind IN ('revert', 'import') AND t.of_tx >= sqlc.arg(desde)::bigint
    UNION ALL
    SELECT u.tx, u.of_tx FROM proposal_undos u WHERE u.project_id = sqlc.arg(project_id)::uuid AND u.of_tx >= sqlc.arg(desde)::bigint
) v
JOIN trunk_index i ON i.project_id = sqlc.arg(project_id)::uuid AND i.tx = v.tx
ORDER BY v.tx DESC;

-- name: PieGasto :many
-- Los tokens que cada agente declaró desde el día `since`.
SELECT u.handle::text AS agente,
    sum(t.input_tokens + t.output_tokens + t.cache_read_tokens + t.cache_write_tokens)::bigint AS tokens
FROM agent_token_usage t
JOIN users u ON u.id = t.account_id AND u.kind = 'agent'
LEFT JOIN users r ON r.id = u.responsible_user_id
WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.day >= sqlc.arg(since)::date
  AND NOT coalesce(r.profile_hidden, u.profile_hidden)
GROUP BY u.handle;
