-- Cortacircuitos de la cola de agentes (internal/issues/cortacircuitos.go, docs/diseno/CORTACIRCUITOS.md).

-- name: BreakerSettings :one
SELECT * FROM queue_breakers WHERE project_id = $1;

-- name: BreakerSettingsSet :exec
INSERT INTO queue_breakers (project_id, reverts, hours, updated_by)
VALUES (sqlc.arg(project_id), sqlc.arg(reverts), sqlc.arg(hours), sqlc.narg(updated_by))
ON CONFLICT (project_id) DO UPDATE SET reverts = EXCLUDED.reverts, hours = EXCLUDED.hours, updated_by = EXCLUDED.updated_by,
    updated_at = now();

-- name: BreakerSettingsOff :exec
DELETE FROM queue_breakers WHERE project_id = $1;

-- name: BreakerStopFor :one
-- El freno abierto de un agente, por su nombre o por su cuenta.
SELECT * FROM queue_breaker_stops
WHERE project_id = sqlc.arg(project_id) AND lifted_at IS NULL
  AND (lower(agent) = lower(sqlc.arg(agent)::text) OR agent_user = sqlc.narg(agent_user)::uuid)
ORDER BY stopped_at LIMIT 1;

-- name: BreakerStopsOpen :many
SELECT * FROM queue_breaker_stops WHERE project_id = $1 AND lifted_at IS NULL ORDER BY stopped_at, agent;

-- name: BreakerStopsIn :many
SELECT * FROM queue_breaker_stops WHERE project_id = ANY(sqlc.arg(ids)::uuid[]) AND lifted_at IS NULL ORDER BY stopped_at, agent;

-- name: BreakerStopInsert :one
-- Sin fila: ya estaba frenado. responsible solo se guarda si es una cuenta (una organización no lo es).
INSERT INTO queue_breaker_stops (project_id, agent, agent_user, responsible, txs, hours, stopped_at)
VALUES (sqlc.arg(project_id), sqlc.arg(agent), sqlc.narg(agent_user),
    (SELECT u.id FROM users u WHERE u.id = sqlc.narg(responsible)::uuid AND u.kind = 'person'),
    sqlc.arg(txs)::bigint[], sqlc.arg(hours), sqlc.arg(stopped_at)::timestamptz)
ON CONFLICT DO NOTHING
RETURNING *;

-- name: BreakerStopNoticed :exec
UPDATE queue_breaker_stops SET noticed_at = sqlc.arg(noticed_at)::timestamptz WHERE id = sqlc.arg(id);

-- name: BreakerStopLift :execrows
UPDATE queue_breaker_stops SET lifted_at = sqlc.arg(lifted_at)::timestamptz, lifted_by = sqlc.arg(lifted_by)::uuid
WHERE project_id = sqlc.arg(project_id) AND lower(agent) = lower(sqlc.arg(agent)::text) AND lifted_at IS NULL;

-- name: BreakerStopLiftAll :exec
UPDATE queue_breaker_stops SET lifted_at = sqlc.arg(lifted_at)::timestamptz, lifted_by = sqlc.arg(lifted_by)::uuid
WHERE project_id = sqlc.arg(project_id) AND lifted_at IS NULL;

-- name: BreakerLastLift :one
-- Cuándo se le volvió a habilitar por última vez: lo revertido antes ya no cuenta.
SELECT COALESCE(max(lifted_at), 'epoch'::timestamptz)::timestamptz AS lifted_at FROM queue_breaker_stops
WHERE project_id = sqlc.arg(project_id)
  AND (lower(agent) = lower(sqlc.arg(agent)::text) OR agent_user = sqlc.narg(agent_user)::uuid);

-- name: BreakerReverted :many
-- Los cambios de un agente revertidos desde since y quién revirtió cada uno. No salen lo que revirtió él mismo ni las
-- reversiones que alguien deshizo. Quién cuenta (el verificador o una persona) lo decide el código.
SELECT l.tx, r.tx AS revert_tx, r.agent AS reverted_by
FROM trunk_index r
JOIN trunk_index l ON l.project_id = r.project_id AND l.tx = r.of_tx AND l.kind = 'land'
WHERE r.project_id = sqlc.arg(project_id) AND r.kind = 'revert' AND r.landed_at > sqlc.arg(since)::timestamptz
  AND lower(l.agent) = lower(sqlc.arg(agent)::text) AND lower(r.agent) <> lower(l.agent)
  AND NOT EXISTS (SELECT 1 FROM trunk_index u WHERE u.project_id = r.project_id AND u.kind = 'revert' AND u.of_tx = r.tx)
UNION ALL
SELECT l.tx, d.tx AS revert_tx, d.agent AS reverted_by
FROM proposal_undos x
JOIN trunk_index d ON d.project_id = x.project_id AND d.tx = x.tx
JOIN trunk_index l ON l.project_id = x.project_id AND l.tx = x.of_tx AND l.kind = 'land'
WHERE x.project_id = sqlc.arg(project_id) AND d.landed_at > sqlc.arg(since)::timestamptz
  AND lower(l.agent) = lower(sqlc.arg(agent)::text) AND lower(d.agent) <> lower(l.agent)
  AND NOT EXISTS (SELECT 1 FROM trunk_index u WHERE u.project_id = d.project_id AND u.kind = 'revert' AND u.of_tx = d.tx)
ORDER BY 1, 2;

-- name: BreakerAgentAccounts :many
-- Las cuentas de agente con algún cambio revertido desde since, para mirarlas sin esperar a que pidan trabajo.
SELECT DISTINCT u.id, u.handle, u.responsible_user_id
FROM trunk_index r
JOIN trunk_index l ON l.project_id = r.project_id AND l.tx = r.of_tx AND l.kind = 'land'
JOIN users u ON u.handle = lower(l.agent) AND u.kind = 'agent'
WHERE r.project_id = sqlc.arg(project_id) AND r.kind = 'revert' AND r.landed_at > sqlc.arg(since)::timestamptz
ORDER BY u.handle;
