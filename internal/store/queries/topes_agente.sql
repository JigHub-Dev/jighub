-- Topes por agente (internal/topesagente).

-- name: AgentLimitsGet :one
SELECT * FROM agent_limits WHERE agent_id = $1;

-- name: AgentLimitsPut :exec
-- files_from solo se mueve si cambia el tope de archivos: guardar otra cosa no perdona un cambio grande.
INSERT INTO agent_limits (agent_id, per_hour, max_files, set_by, files_from, updated_at)
VALUES (sqlc.arg(agent_id), sqlc.narg(per_hour), sqlc.narg(max_files), sqlc.arg(set_by)::uuid, sqlc.arg(now)::timestamptz, sqlc.arg(now)::timestamptz)
ON CONFLICT (agent_id) DO UPDATE SET
    per_hour = EXCLUDED.per_hour, max_files = EXCLUDED.max_files, set_by = EXCLUDED.set_by, updated_at = EXCLUDED.updated_at,
    files_from = CASE WHEN agent_limits.max_files IS NOT DISTINCT FROM EXCLUDED.max_files THEN agent_limits.files_from
                      ELSE EXCLUDED.files_from END;

-- name: AgentLimitsDelete :exec
DELETE FROM agent_limits WHERE agent_id = $1;

-- name: AgentLimitsResume :exec
UPDATE agent_limits SET resumed_at = sqlc.arg(now)::timestamptz WHERE agent_id = sqlc.arg(agent_id);

-- name: AgentLandsSince :many
SELECT landed_at FROM trunk_index
WHERE agent = sqlc.arg(agent) AND octet_length(agent) <= 1000 AND kind = 'land' AND landed_at > sqlc.arg(since)::timestamptz
ORDER BY landed_at DESC LIMIT sqlc.arg(max_rows);

-- name: AgentBigLand :one
SELECT project_id, tx, files FROM trunk_index
WHERE agent = sqlc.arg(agent) AND octet_length(agent) <= 1000 AND kind = 'land' AND landed_at > sqlc.arg(since)::timestamptz AND files > sqlc.arg(max_files)::integer
ORDER BY landed_at DESC LIMIT 1;
