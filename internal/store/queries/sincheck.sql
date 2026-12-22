-- Por qué entró un @N de principal sin `check` (evento `land_entered` de jig; internal/live/sincheck.go).

-- name: RecordCheckSkip :exec
INSERT INTO land_check_skips (project_id, tx, reason, seen_ms)
VALUES (sqlc.arg(project_id), sqlc.arg(tx), sqlc.arg(reason), sqlc.arg(seen_ms))
ON CONFLICT (project_id, tx) DO UPDATE SET reason = EXCLUDED.reason, seen_ms = EXCLUDED.seen_ms;

-- name: GetCheckSkip :one
-- Solo el apuntado cerca de la hora del cambio que se mira.
SELECT reason FROM land_check_skips
WHERE project_id = sqlc.arg(project_id) AND tx = sqlc.arg(tx)
  AND seen_ms BETWEEN sqlc.arg(desde_ms)::bigint AND sqlc.arg(hasta_ms)::bigint;
