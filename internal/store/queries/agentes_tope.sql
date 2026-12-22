-- ---- tope de agentes por persona ----

-- name: LockAgentsOfPerson :exec
-- Cierra, hasta el fin de la transacción, las altas y reactivaciones de agentes de una persona: dos a la vez no se saltan su tope.
SELECT pg_advisory_xact_lock(hashtextextended('jighub:agentes-de:' || sqlc.arg(user_id)::uuid::text, 0));

-- name: CountActiveAgentsOfPerson :one
-- Un agente desactivado (revocado) o borrado no cuenta. other_than deja fuera al que se está reactivando.
SELECT count(*)::int FROM users
WHERE kind = 'agent' AND responsible_user_id = sqlc.arg(user_id)::uuid AND disabled_at IS NULL AND deleted_at IS NULL
  AND id <> sqlc.arg(other_than)::uuid;

-- name: ListAgentCreationTimes :many
-- Cuándo creó una persona cada agente desde since, propios y de organizaciones: su tope de altas del día. Sale de las filas de
-- users, que no se borran: desactivar, sacar de la organización o borrar la cuenta del agente no devuelve la plaza.
SELECT created_at FROM users
WHERE kind = 'agent' AND created_by = sqlc.arg(person)::uuid AND created_at > sqlc.arg(since)
ORDER BY created_at;

-- name: GetAgentGrant :one
SELECT max_agents FROM agent_grants WHERE user_id = $1;

-- name: SaveAgentGrant :exec
INSERT INTO agent_grants (user_id, max_agents, set_by, updated_at) VALUES ($1, $2, $3, now())
ON CONFLICT (user_id) DO UPDATE SET max_agents = EXCLUDED.max_agents, set_by = EXCLUDED.set_by, updated_at = now();

-- name: DeleteAgentGrant :exec
DELETE FROM agent_grants WHERE user_id = $1;
