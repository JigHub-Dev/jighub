-- La puerta para gente nueva: códigos por correo, frenos, direcciones demostradas (internal/auth/puerta.go).

-- name: HitThrottle :one
-- Suma un intento a la clave y devuelve cuántos lleva en la ventana en curso y cuándo empezó (para decir cuánto falta).
INSERT INTO auth_throttle (key) VALUES (sqlc.arg(key))
ON CONFLICT (key) DO UPDATE SET
    hits = CASE WHEN auth_throttle.window_start <= now() - make_interval(secs => sqlc.arg(window_seconds)::float8) THEN 1 ELSE auth_throttle.hits + 1 END,
    window_start = CASE WHEN auth_throttle.window_start <= now() - make_interval(secs => sqlc.arg(window_seconds)::float8) THEN now() ELSE auth_throttle.window_start END
RETURNING hits, window_start;

-- name: PeekThrottle :one
-- Lo que lleva la clave en la ventana en curso, sin sumar nada; sin fila, no lleva nada.
SELECT hits, window_start FROM auth_throttle
WHERE key = sqlc.arg(key) AND window_start > now() - make_interval(secs => sqlc.arg(window_seconds)::float8);

-- name: ReturnThrottle :exec
-- Lo contado no llegó a salir: se devuelve.
UPDATE auth_throttle SET hits = hits - 1 WHERE key = sqlc.arg(key) AND hits > 0;

-- name: PurgeThrottle :execrows
DELETE FROM auth_throttle WHERE window_start < now() - interval '1 day';

-- name: DeleteEmailCodes :exec
-- Al usarse un código de una dirección mueren los demás de ella. Pedir otro no anula ninguno: lo puede pedir cualquiera.
DELETE FROM email_codes WHERE email = $1;

-- name: DeleteRecoveryEmailCodesOfUser :exec
-- Antes de cambiar la dirección de una cuenta (y al recuperarla): los códigos de recuperación de sus direcciones mueren.
DELETE FROM email_codes c WHERE c.purpose = 'recuperar' AND c.email IN (
    SELECT a.email FROM account_emails a WHERE a.user_id = sqlc.arg(user_id)::uuid
    UNION SELECT lower(p.email) FROM notification_prefs p WHERE p.user_id = sqlc.arg(user_id)::uuid AND p.email <> ''
    UNION SELECT lower(i.email) FROM identities i
     WHERE i.user_id = sqlc.arg(user_id)::uuid AND i.email IS NOT NULL AND i.email_verified AND i.provider IN ('github', 'google'));

-- name: CreateEmailCode :exec
INSERT INTO email_codes (id, purpose, email, code_hash, expires_at) VALUES ($1, $2, $3, $4, $5);

-- name: GetEmailCode :one
SELECT * FROM email_codes WHERE id = $1 AND purpose = $2 AND expires_at > now();

-- name: AttemptEmailCode :one
-- Gasta un intento antes de comparar: dos peticiones a la vez no se saltan el tope.
UPDATE email_codes SET attempts = attempts + 1
WHERE id = $1 AND purpose = $2 AND expires_at > now() AND verified_at IS NULL AND attempts < sqlc.arg(max_attempts)::int
RETURNING *;

-- name: VerifyEmailCode :execrows
UPDATE email_codes SET verified_at = now(), expires_at = $2 WHERE id = $1 AND verified_at IS NULL;

-- name: TakeVerifiedEmailCode :one
DELETE FROM email_codes WHERE id = $1 AND purpose = $2 AND verified_at IS NOT NULL AND expires_at > now() RETURNING *;

-- name: PurgeEmailCodes :execrows
DELETE FROM email_codes WHERE expires_at <= now();

-- name: EmailInUse :one
-- ¿Alguna cuenta conoce ya esta dirección (en minúsculas)?
SELECT (EXISTS (SELECT 1 FROM account_emails a WHERE a.email = sqlc.arg(email)::text)
    OR EXISTS (SELECT 1 FROM users u WHERE u.email IS NOT NULL AND lower(u.email) = sqlc.arg(email)::text)
    OR EXISTS (SELECT 1 FROM identities i WHERE i.email IS NOT NULL AND lower(i.email) = sqlc.arg(email)::text)
    OR EXISTS (SELECT 1 FROM notification_prefs p WHERE p.email <> '' AND lower(p.email) = sqlc.arg(email)::text))::boolean;

-- name: ListAccountsByProvenEmail :many
-- Personas activas que demostraron la dirección: al darse de alta con ella, con GitHub o Google (verificada) o confirmando
-- la de los avisos. La del directorio o el SSO de una organización no cuenta: la escribe la organización.
SELECT * FROM users u WHERE u.kind = 'person' AND u.disabled_at IS NULL AND u.id IN (
    SELECT a.user_id FROM account_emails a WHERE a.email = sqlc.arg(email)::text
    UNION SELECT i.user_id FROM identities i WHERE i.email IS NOT NULL AND lower(i.email) = sqlc.arg(email)::text AND i.email_verified AND i.provider IN ('github', 'google')
    UNION SELECT p.user_id FROM notification_prefs p WHERE p.email <> '' AND lower(p.email) = sqlc.arg(email)::text
) ORDER BY u.handle;

-- name: AddAccountEmail :exec
INSERT INTO account_emails (email, user_id) VALUES ($1, $2) ON CONFLICT (email) DO NOTHING;

-- name: ReplaceAccountEmail :exec
-- Quien se dio de alta con correo y confirma otra dirección deja de poder recuperar la cuenta con la anterior.
WITH viejas AS (DELETE FROM account_emails a WHERE a.user_id = sqlc.arg(user_id) AND a.email <> sqlc.arg(email)::text RETURNING a.user_id)
INSERT INTO account_emails (email, user_id) SELECT sqlc.arg(email)::text, v.user_id FROM viejas v LIMIT 1 ON CONFLICT (email) DO NOTHING;

-- name: HandleLookalikeExists :one
SELECT (EXISTS (SELECT 1 FROM users WHERE jighub_esqueleto(handle) = sqlc.arg(skeleton)::text)
    OR EXISTS (SELECT 1 FROM organizations WHERE jighub_esqueleto(slug) = sqlc.arg(skeleton)::text)
    OR EXISTS (SELECT 1 FROM user_handles WHERE jighub_esqueleto(handle) = sqlc.arg(skeleton)::text)
    OR EXISTS (SELECT 1 FROM renamed_names WHERE kind <> 'project' AND jighub_esqueleto(slug) = sqlc.arg(skeleton)::text))::boolean;

-- name: GetCeremony :one
SELECT * FROM auth_ceremonies WHERE id = $1 AND kind = $2 AND expires_at > now();

-- name: MailSentOn :one
-- Cuántos correos lleva gastados el cupo de ese día (0 si aún no hay fila). Solo mira: reservar es TakeMailSlot.
SELECT COALESCE((SELECT sent FROM mail_days WHERE day = sqlc.arg(day)), 0)::int;
