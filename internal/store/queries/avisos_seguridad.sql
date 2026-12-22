-- Avisos de seguridad de la cuenta (internal/notify/seguridad.go).

-- name: ListPendingSecurityNotices :many
-- Hechos de seguridad del último día en la auditoría que todavía no tienen su evento «seguridad:<id>». La persona avisada es
-- la cuenta del recurso (aunque el cambio lo hiciera otra: la línea de comandos, un directorio SCIM, un dueño que borra una
-- conexión SSO) y, si el recurso no es una cuenta, quien hizo la acción. Autorizar una aplicación o una máquina
-- limitada a varias organizaciones deja una línea por organización en la misma transacción: se avisa una vez.
SELECT a.id, a.at, a.action, a.resource_id, a.ip, a.detail, u.id AS user_id
FROM audit_events a
JOIN users u ON u.id = COALESCE((SELECT h.id FROM users h WHERE a.resource_kind = 'user' AND h.handle = a.resource_id), a.actor_id)
WHERE a.action = ANY(sqlc.arg(actions)::text[]) AND a.result = 'ok' AND a.at > now() - interval '1 day' AND u.kind = 'person'
  AND NOT EXISTS (SELECT 1 FROM events e WHERE e.dedupe_key = 'seguridad:' || a.id::text)
  AND NOT (a.action IN ('oauth.grant.created', 'device.approved') AND EXISTS (
        SELECT 1 FROM audit_events b WHERE b.action = a.action AND b.resource_id = a.resource_id AND b.at = a.at AND b.id < a.id))
ORDER BY a.at, a.id
LIMIT sqlc.arg(max_rows);
