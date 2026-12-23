-- Troncos de un agente (migración 20261231620600_troncos_de_agentes.sql). Sin fila, el agente puede en todos.

-- name: AgentTrunksGet :one
SELECT trunks FROM agent_trunks WHERE agent_id = sqlc.arg(agent_id);

-- name: AgentTrunksPut :exec
INSERT INTO agent_trunks (agent_id, trunks, updated_by)
VALUES (sqlc.arg(agent_id), sqlc.arg(trunks), sqlc.narg(updated_by))
ON CONFLICT (agent_id) DO UPDATE SET trunks = excluded.trunks, updated_by = excluded.updated_by, updated_at = now();

-- name: AgentTrunksDelete :exec
DELETE FROM agent_trunks WHERE agent_id = sqlc.arg(agent_id);
