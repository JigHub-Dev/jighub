-- Avisos a una persona de que otra la sumó a un equipo, la quitó de él o la sacó de la organización
-- (internal/notify/pertenencia.go).

-- name: ListPendingMembershipNotices :many
-- Del último día y sin avisar: la persona es la del recurso, nunca quien lo hizo. Quitar y volver a poner avisa una vez al
-- día por sentido y destino. Quien aceptó una petición ya recibe la respuesta, y a quien bloqueó al autor no le llega.
SELECT a.id, a.at, a.action, a.detail, u.id AS user_id, coalesce(w.handle, '')::text AS actor_handle
FROM audit_events a
JOIN users u ON u.handle = a.resource_id AND u.kind = 'person' AND u.disabled_at IS NULL
LEFT JOIN users w ON w.id = a.actor_id
WHERE a.action = ANY(sqlc.arg(actions)::text[]) AND a.resource_kind = 'user' AND a.result = 'ok'
  AND a.at > now() - interval '1 day'
  AND a.actor_id IS DISTINCT FROM u.id
  AND a.detail->>'por_peticion' IS NULL
  AND NOT EXISTS (SELECT 1 FROM user_blocks k WHERE k.blocker_id = u.id AND k.blocked_id = a.actor_id)
  AND NOT EXISTS (SELECT 1 FROM events e WHERE e.dedupe_key = 'pertenencia:' || a.id::text)
  AND NOT EXISTS (SELECT 1 FROM audit_events b WHERE b.action = a.action AND b.resource_kind = 'user' AND b.resource_id = a.resource_id
        AND b.id < a.id AND b.at > a.at - interval '1 day'
        AND b.detail->>'organización' IS NOT DISTINCT FROM a.detail->>'organización'
        AND b.detail->>'equipo' IS NOT DISTINCT FROM a.detail->>'equipo')
ORDER BY a.at, a.id
LIMIT sqlc.arg(max_rows);
