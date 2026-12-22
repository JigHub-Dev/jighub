-- Sesiones activas, dispositivos conocidos y avisos de acceso nuevo (internal/auth/sesiones.go).

-- name: ListSessionsOfUser :many
SELECT s.id, s.device, s.user_agent, s.ip, s.last_ip, s.created_at, s.last_seen_at, s.expires_at,
       (s.token_hash = $2)::boolean AS is_current,
       EXISTS (SELECT 1 FROM login_alerts a WHERE a.session_id = s.id AND a.seen_at IS NULL)::boolean AS is_new
FROM sessions s
WHERE s.user_id = $1 AND s.expires_at > now() AND s.last_seen_at > now() - interval '14 days'
ORDER BY is_current DESC, s.last_seen_at DESC;

-- name: GetSessionID :one
SELECT id FROM sessions WHERE token_hash = $1 AND expires_at > now() AND last_seen_at > now() - interval '14 days';

-- El hash que tiene ahora una sesión abierta. La copia en cola guarda su id: «Confirma que eres tú» cambia el hash y no el id.
-- name: GetSessionTokenHash :one
SELECT token_hash FROM sessions WHERE id = $1 AND user_id = $2 AND expires_at > now() AND last_seen_at > now() - interval '14 days';

-- name: RevokeSessionOfUser :one
DELETE FROM sessions WHERE id = $1 AND user_id = $2 RETURNING *;

-- name: RevokeOtherSessions :execrows
DELETE FROM sessions WHERE user_id = $1 AND token_hash <> $2;

-- name: RevokeAllSessionsOfUser :execrows
DELETE FROM sessions WHERE user_id = $1;

-- name: CountKnownDevices :one
SELECT count(*) FROM known_devices WHERE user_id = $1;

-- name: UpsertKnownDevice :one
INSERT INTO known_devices (user_id, fingerprint, label, first_ip, last_ip) VALUES ($1, $2, $3, $4, $4)
ON CONFLICT (user_id, fingerprint) DO UPDATE SET label = EXCLUDED.label, last_ip = EXCLUDED.last_ip, last_seen_at = now()
RETURNING (xmax = 0)::boolean AS inserted;

-- name: CreateLoginAlert :exec
INSERT INTO login_alerts (user_id, session_id, device, ip) VALUES ($1, $2, $3, $4);

-- name: ListPendingLoginAlerts :many
SELECT a.id, a.device, a.ip, a.created_at FROM login_alerts a
WHERE a.user_id = $1 AND a.seen_at IS NULL AND a.created_at > now() - interval '30 days'
  AND a.session_id IS DISTINCT FROM (SELECT s.id FROM sessions s WHERE s.token_hash = $2)
ORDER BY a.created_at DESC LIMIT 5;

-- name: MarkLoginAlertsSeen :exec
UPDATE login_alerts SET seen_at = now() WHERE user_id = $1 AND seen_at IS NULL;

-- name: PurgeKnownDevices :execrows
DELETE FROM known_devices WHERE last_seen_at < now() - interval '1 year';

-- name: PurgeLoginAlerts :execrows
DELETE FROM login_alerts WHERE created_at < now() - interval '90 days';

-- name: SetSessionExpiry :exec
UPDATE sessions SET expires_at = $2 WHERE token_hash = $1 AND expires_at > now();
