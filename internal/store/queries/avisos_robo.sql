-- Avisos ante robo de cuenta: confirmación de la dirección de correo, correos de seguridad a direcciones concretas y
-- solicitudes de aplicaciones que esperan a un dueño (internal/notify, internal/accounts/correo_avisos.go).

-- name: GetPendingEmailConfirmation :one
SELECT email, expires_at FROM email_confirmations WHERE user_id = $1 AND done_at IS NULL AND expires_at > now();

-- name: UpsertEmailConfirmation :execrows
-- Una petición nueva invalida el enlace anterior. Como mucho tres por día y cuenta: con 0 filas, se pasó el tope.
INSERT INTO email_confirmations (user_id, email, expires_at) VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE SET email = EXCLUDED.email, token_hash = NULL, sent_at = NULL, done_at = NULL, created_at = now(), expires_at = EXCLUDED.expires_at,
    requests = CASE WHEN email_confirmations.window_start < now() - interval '1 day' THEN 1 ELSE email_confirmations.requests + 1 END,
    window_start = CASE WHEN email_confirmations.window_start < now() - interval '1 day' THEN now() ELSE email_confirmations.window_start END
WHERE email_confirmations.requests < 3 OR email_confirmations.window_start < now() - interval '1 day';

-- name: CloseEmailConfirmation :execrows
UPDATE email_confirmations SET done_at = now(), token_hash = NULL WHERE user_id = $1 AND done_at IS NULL;

-- name: PeekEmailConfirmation :one
SELECT email FROM email_confirmations WHERE user_id = $1 AND token_hash = $2 AND done_at IS NULL AND expires_at > now();

-- name: TakeEmailConfirmation :one
-- El enlace es de un solo uso.
UPDATE email_confirmations SET done_at = now(), token_hash = NULL
WHERE user_id = $1 AND token_hash = $2 AND done_at IS NULL AND expires_at > now() RETURNING email;

-- name: ListUnsentEmailConfirmations :many
SELECT c.user_id, c.email, u.handle FROM email_confirmations c
JOIN users u ON u.id = c.user_id
WHERE c.sent_at IS NULL AND c.done_at IS NULL AND c.expires_at > now()
ORDER BY c.created_at
LIMIT $1;

-- name: SetEmailConfirmationToken :execrows
UPDATE email_confirmations SET token_hash = $3 WHERE user_id = $1 AND email = $2 AND done_at IS NULL;

-- name: MarkEmailConfirmationSent :exec
UPDATE email_confirmations SET sent_at = now() WHERE user_id = $1 AND token_hash = $2;

-- name: SetNoticeEmail :exec
INSERT INTO notification_prefs (user_id, email) VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE SET email = EXCLUDED.email, updated_at = now();

-- name: InsertSecurityMail :exec
INSERT INTO security_mails (user_id, address, subject, body, href) VALUES ($1, $2, $3, $4, $5);

-- name: ListPendingSecurityMails :many
SELECT m.id, m.address, m.subject, m.body, m.href, u.handle, u.display_name FROM security_mails m
JOIN users u ON u.id = m.user_id
WHERE m.sent_at IS NULL AND m.created_at > now() - interval '7 days' AND u.quarantined_at IS NULL
ORDER BY m.id
LIMIT $1;

-- name: MarkSecurityMailSent :exec
UPDATE security_mails SET sent_at = now(), address = CASE WHEN href = 'baja' THEN '' ELSE address END WHERE id = $1;

-- name: PurgeFormerSecurityAddresses :exec
-- Pasada una semana se olvidan, salvo que todavía las necesite un aviso de seguridad sin enviar.
DELETE FROM former_security_addresses f WHERE f.replaced_at < now() - interval '7 days'
  AND NOT EXISTS (SELECT 1 FROM notifications n WHERE n.user_id = f.user_id AND n.kind = 'seguridad' AND n.emailed_at IS NULL AND n.created_at > now() - interval '7 days'
                  AND (n.detail->>'at')::timestamptz <= f.replaced_at);

-- name: PurgeSecurityMails :exec
DELETE FROM security_mails WHERE created_at < now() - interval '7 days';

-- name: ListHandlesWithIdentity :many
SELECT DISTINCT u.handle FROM identities i JOIN users u ON u.id = i.user_id WHERE i.provider = $1;

-- name: ListUnnotifiedAppRequests :many
-- Solicitudes vivas que todavía no tienen su evento. La clave lleva la hora de la petición: descartada y vuelta a pedir es otra
-- solicitud; reintentar la misma no crea fila nueva (oauth_org_requests es única por organización, aplicación y persona).
SELECT r.org_id, r.app_id, a.name AS app_name, u.id AS user_id, u.handle, o.slug AS org_slug, o.name AS org_name,
       ('solicitud-app:' || r.org_id::text || ':' || r.app_id::text || ':' || r.user_id::text || ':' || extract(epoch from r.requested_at)::text)::text AS dedupe_key
FROM oauth_org_requests r
JOIN oauth_apps a ON a.id = r.app_id
JOIN users u ON u.id = r.user_id
JOIN organizations o ON o.id = r.org_id
WHERE NOT EXISTS (SELECT 1 FROM events e WHERE e.dedupe_key =
      'solicitud-app:' || r.org_id::text || ':' || r.app_id::text || ':' || r.user_id::text || ':' || extract(epoch from r.requested_at)::text)
ORDER BY r.requested_at
LIMIT $1;

-- name: CloseAppRequestNotices :exec
-- La solicitud ya se aprobó o descartó: su aviso deja de esperar a nadie.
UPDATE notifications SET state = 'hecha', done_at = now() WHERE kind = 'solicitud-app' AND subject = $1 AND state <> 'hecha';

-- name: GetEmailConfirmationWindow :one
-- Desde cuándo cuenta el tope de peticiones de UpsertEmailConfirmation: un día después vuelve a caber.
SELECT window_start FROM email_confirmations WHERE user_id = $1;
