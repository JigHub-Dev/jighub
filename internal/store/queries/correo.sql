-- name: TakeMailSlot :one
-- Reserva un envío del día si lo que va gastado no llega al techo de esa clase; sin fila no hay hueco. El techo es siempre >= 1.
INSERT INTO mail_days (day, sent) VALUES (sqlc.arg(day), 1)
ON CONFLICT (day) DO UPDATE SET sent = mail_days.sent + 1 WHERE mail_days.sent < sqlc.arg(ceiling)::int
RETURNING sent;

-- name: ReturnMailSlot :exec
-- El envío falló: el hueco vuelve.
UPDATE mail_days SET sent = sent - 1 WHERE day = sqlc.arg(day) AND sent > 0;

-- name: ClaimMailWarning :execrows
-- Un solo aviso a la administración por día.
INSERT INTO mail_days (day, warned) VALUES (sqlc.arg(day), true)
ON CONFLICT (day) DO UPDATE SET warned = true WHERE NOT mail_days.warned;

-- name: ListInstanceAdminMails :many
SELECT COALESCE(NULLIF(u.email, ''), p.email, '')::text AS email FROM users u
LEFT JOIN notification_prefs p ON p.user_id = u.id
WHERE u.is_instance_admin AND u.disabled_at IS NULL AND COALESCE(NULLIF(u.email, ''), p.email, '') <> ''
ORDER BY u.handle LIMIT 3;

-- name: ListInstanceAdminMailLanguages :many
-- Los mismos de ListInstanceAdminMails, con el idioma que eligió cada uno (vacío si no ha elegido).
SELECT COALESCE(NULLIF(u.email, ''), p.email, '')::text AS email, u.language FROM users u
LEFT JOIN notification_prefs p ON p.user_id = u.id
WHERE u.is_instance_admin AND u.disabled_at IS NULL AND COALESCE(NULLIF(u.email, ''), p.email, '') <> ''
ORDER BY u.handle LIMIT 3;

-- name: GetMailRetry :one
SELECT attempts, next_try FROM mail_retries WHERE address = $1;

-- name: BumpMailRetry :one
-- Otro fallo pasajero: la espera se dobla desde un minuto, hasta seis horas.
INSERT INTO mail_retries (address, attempts, next_try) VALUES (sqlc.arg(address), 1, sqlc.arg(now)::timestamptz + interval '1 minute')
ON CONFLICT (address) DO UPDATE SET attempts = mail_retries.attempts + 1,
    next_try = sqlc.arg(now)::timestamptz + LEAST(interval '1 minute' * power(2, mail_retries.attempts), interval '6 hours'), updated_at = now()
RETURNING attempts;

-- name: DeleteMailRetry :exec
DELETE FROM mail_retries WHERE address = $1;

-- name: PurgeMailRetries :exec
DELETE FROM mail_retries WHERE updated_at < now() - interval '8 days';

-- name: SuppressMail :exec
INSERT INTO mail_suppressed (address) VALUES ($1) ON CONFLICT DO NOTHING;

-- name: UnsuppressMail :exec
DELETE FROM mail_suppressed WHERE address = $1;

-- name: IsMailSuppressed :one
SELECT EXISTS (SELECT 1 FROM mail_suppressed WHERE address = $1)::boolean;

-- name: ListSuppressedMail :many
SELECT address FROM mail_suppressed WHERE address = ANY(sqlc.arg(addresses)::text[]) ORDER BY address;
