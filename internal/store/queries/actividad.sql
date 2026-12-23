-- Actividad de lo que sigues y resumen semanal (docs/COMUNIDAD-WEB.md, «Actividad»).

-- name: ListFollowerIDs :many
-- Personas con cuenta activa que siguen algo (cuentas, organizaciones o temas): a ellas les toca el resumen semanal. Los
-- agentes no reciben avisos.
SELECT u.id
FROM users u
WHERE u.kind = 'person' AND u.disabled_at IS NULL
  AND (EXISTS (SELECT 1 FROM follows f WHERE f.follower_id = u.id)
    OR EXISTS (SELECT 1 FROM topic_follows t WHERE t.user_id = u.id))
ORDER BY u.id;

-- name: HubEventExists :one
SELECT EXISTS (SELECT 1 FROM events WHERE dedupe_key = $1);

-- name: ListWatchedProjectIDs :many
-- Proyectos que la persona observa de forma explícita (y no en silencio).
SELECT project_id FROM project_subscriptions WHERE user_id = $1 AND explicit AND level <> 'silencio';
