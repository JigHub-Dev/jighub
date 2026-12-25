-- Lo que el vigilante (internal/live) recuerda entre arranques.

-- name: GetSeenTrunks :one
SELECT COALESCE(seen_trunks, '{}')::jsonb AS seen FROM land_diary_cursor WHERE project_id = $1;

-- name: SaveSeenTrunks :exec
INSERT INTO land_diary_cursor (project_id, seq, seen_trunks) VALUES (sqlc.arg(project_id), 0, sqlc.arg(seen)::jsonb)
ON CONFLICT (project_id) DO UPDATE SET seen_trunks = EXCLUDED.seen_trunks;

-- name: ListIncidentsLeftOpen :many
-- Asuntos de los incidentes avisados cuyo cierre no salió.
SELECT e.subject FROM events e
WHERE e.project_id = $1 AND e.kind = 'incidente'
  AND NOT EXISTS (SELECT 1 FROM events c WHERE c.project_id = e.project_id AND c.kind = 'incidente-cerrado' AND c.subject = e.subject)
ORDER BY e.id;

-- name: FirstLandSince :one
-- El primer land de principal que entró desde `since`; 0 si ninguno.
SELECT COALESCE(min(tx), 0)::bigint FROM trunk_index
WHERE project_id = $1 AND kind = 'land' AND landed_at >= sqlc.arg(since)::timestamptz;

-- name: LandRevertedPublished :one
-- Si ya se publicó la reversión de ese land de principal.
SELECT EXISTS (SELECT 1 FROM events WHERE project_id = sqlc.arg(project_id)::uuid AND kind = 'reversion'
  AND data->>'revierte' = sqlc.arg(tx)::text AND data->>'trunk' IS NULL);
