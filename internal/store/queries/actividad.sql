-- Actividad de lo que sigues y resumen semanal (docs/COMUNIDAD-WEB.md, «Actividad»).

-- name: ListFollowerIDs :many
-- Personas con cuenta activa que siguen a alguien: a ellas les toca el resumen semanal. Los agentes no reciben avisos.
SELECT DISTINCT f.follower_id
FROM follows f JOIN users u ON u.id = f.follower_id
WHERE u.kind = 'person' AND u.disabled_at IS NULL
ORDER BY f.follower_id;

-- name: HubEventExists :one
SELECT EXISTS (SELECT 1 FROM events WHERE dedupe_key = $1);

-- name: ListWatchedProjectIDs :many
-- Proyectos que la persona observa de forma explícita (y no en silencio).
SELECT project_id FROM project_subscriptions WHERE user_id = $1 AND explicit AND level <> 'silencio';
