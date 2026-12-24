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
SELECT project_id, tx, landed_at FROM trunk_index
WHERE agent = sqlc.arg(agent) AND octet_length(agent) <= 1000 AND kind = 'land' AND landed_at > sqlc.arg(since)::timestamptz
ORDER BY landed_at DESC LIMIT sqlc.arg(max_rows);

-- name: AgentBigLand :one
SELECT project_id, tx, files FROM trunk_index
WHERE agent = sqlc.arg(agent) AND octet_length(agent) <= 1000 AND kind = 'land' AND landed_at > sqlc.arg(since)::timestamptz AND files > sqlc.arg(max_files)::integer
ORDER BY landed_at DESC LIMIT 1;

-- name: AgentUnindexedLands :many
SELECT project_id, tx, files, landed_at FROM agent_unindexed_lands
WHERE agent = sqlc.arg(agent) AND landed_at > sqlc.arg(since)::timestamptz
ORDER BY landed_at DESC LIMIT sqlc.arg(max_rows);

-- name: AddUnindexedLand :exec
INSERT INTO agent_unindexed_lands (project_id, tx, agent, files, landed_at)
VALUES (sqlc.arg(project_id), sqlc.arg(tx), sqlc.arg(agent), sqlc.arg(files), sqlc.arg(landed_at)::timestamptz)
ON CONFLICT (project_id, tx) DO NOTHING;

-- name: AgentLandScope :many
SELECT s.project_id, p.jigd_project, s.seen_at, COALESCE(t.indexed_tip, 0)::bigint AS indexed_tip
FROM agent_land_scope s
JOIN projects p ON p.id = s.project_id
LEFT JOIN trunk_index_state t ON t.project_id = s.project_id
WHERE s.agent = sqlc.arg(agent)
ORDER BY s.project_id;

-- name: AgentLandScopeSeen :exec
INSERT INTO agent_land_scope (agent, project_id, seen_at)
SELECT sqlc.arg(agent)::text, p.id, sqlc.arg(seen_at)::timestamptz FROM projects p
WHERE p.jigd_project = ANY(sqlc.arg(names)::text[]) OR sqlc.arg(every)::boolean
ON CONFLICT (agent, project_id) DO UPDATE SET seen_at = EXCLUDED.seen_at;

-- name: AgentLandScopeForget :exec
DELETE FROM agent_land_scope WHERE agent = sqlc.arg(agent) AND project_id = sqlc.arg(project_id) AND seen_at = sqlc.arg(seen_at)::timestamptz;
