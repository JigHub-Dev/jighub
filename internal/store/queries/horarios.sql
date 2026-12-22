-- Horarios de agentes (migración 20261231620500_horarios_de_agentes.sql, internal/horario). Sin fila, el agente puede siempre.

-- name: AgentHoursGet :one
SELECT timezone, days, from_min, to_min FROM agent_hours WHERE agent_id = sqlc.arg(agent_id);

-- name: AgentHoursPut :exec
INSERT INTO agent_hours (agent_id, timezone, days, from_min, to_min, updated_by)
VALUES (sqlc.arg(agent_id), sqlc.arg(timezone), sqlc.arg(days), sqlc.arg(from_min), sqlc.arg(to_min), sqlc.narg(updated_by))
ON CONFLICT (agent_id) DO UPDATE SET timezone = excluded.timezone, days = excluded.days, from_min = excluded.from_min,
    to_min = excluded.to_min, updated_by = excluded.updated_by, updated_at = now();

-- name: AgentHoursDelete :exec
DELETE FROM agent_hours WHERE agent_id = sqlc.arg(agent_id);
