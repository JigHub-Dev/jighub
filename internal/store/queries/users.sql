-- name: CountUsers :one
SELECT count(*) FROM users;

-- Las plazas ocupadas del tope de cuentas: las suspendidas y las borradas dejan libre la suya.
-- name: CountPeople :one
SELECT count(*) FROM users u WHERE u.kind = 'person' AND u.deleted_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM account_suspensions s WHERE s.user_id = u.id);

-- Las altas desde `since`, para el tope por día: cuentan también las que ya se suspendieron o borraron.
-- name: CountSignupsSince :one
SELECT count(*) FROM users WHERE kind = 'person' AND created_at > sqlc.arg(since)::timestamptz;

-- El alta que ocupa la última plaza del día (pos = tope - 1): cuando cumple 24 h vuelve a haber sitio. Sin fila, hay sitio.
-- name: SignupSlotTakenAt :one
SELECT created_at FROM users WHERE kind = 'person' AND created_at > sqlc.arg(since)::timestamptz
ORDER BY created_at DESC OFFSET sqlc.arg(pos)::int LIMIT 1;

-- name: CreateUser :one
INSERT INTO users (handle, display_name) VALUES ($1, $2) RETURNING *;

-- Con id propio: la passkey del alta ya lleva ese id como identificador de usuario (userHandle) y la entrada sin usuario lo busca.
-- name: CreateUserWithID :one
INSERT INTO users (id, handle, display_name) VALUES ($1, $2, $3) RETURNING *;

-- name: GetUser :one
SELECT * FROM users WHERE id = $1;

-- name: UsersByIDs :many
SELECT * FROM users WHERE id = ANY(sqlc.arg(ids)::uuid[]);

-- name: GetUserByHandle :one
SELECT * FROM users WHERE handle = $1;

-- name: AddCredential :exec
INSERT INTO webauthn_credentials (credential_id, user_id, name, credential) VALUES ($1, $2, $3, $4);

-- name: ListCredentials :many
SELECT * FROM webauthn_credentials WHERE user_id = $1 ORDER BY created_at;

-- name: UpdateCredential :exec
UPDATE webauthn_credentials SET credential = $2, last_used_at = now() WHERE credential_id = $1;

-- name: CreateCeremony :one
INSERT INTO auth_ceremonies (kind, user_id, data, expires_at) VALUES ($1, $2, $3, $4) RETURNING id;

-- name: TakeCeremony :one
DELETE FROM auth_ceremonies WHERE id = $1 AND kind = $2 AND expires_at > now() RETURNING *;

-- name: PurgeCeremonies :execrows
DELETE FROM auth_ceremonies WHERE expires_at <= now();

-- name: CreateSession :exec
INSERT INTO sessions (id, token_hash, user_id, expires_at, user_agent, ip, last_ip, device) VALUES ($1, $2, $3, $4, $5, $6, $6, $7);

-- Una sesión vive hasta expires_at (30 días) y mientras no lleve 14 días sin uso. La misma condición va en toda consulta que
-- dé una sesión por abierta (sesiones.sql, confirmar.sql, admin.sql).
-- Una sesión nacida del SSO de una organización (sso_only_org_id) solo se da por abierta a quien pregunta desde esa
-- organización (sso_org): sin decirlo, no vale. La regla de qué peticiones son «desde» ella está en internal/web/sso_alcance.go.
-- name: GetSessionUser :one
SELECT u.* FROM sessions s JOIN users u ON u.id = s.user_id
 WHERE s.token_hash = sqlc.arg(token_hash) AND s.expires_at > now() AND s.last_seen_at > now() - interval '14 days' AND u.disabled_at IS NULL AND u.quarantined_at IS NULL
   AND (s.sso_only_org_id IS NULL OR s.sso_only_org_id = sqlc.narg(sso_org)::uuid);

-- Si la sesión nació del SSO de una organización: cuál, de quién es y si es de las que abren la cuenta entera (la instalación
-- de una sola empresa, ver la función en la migración).
-- name: GetSessionSSOScope :one
SELECT s.user_id, o.id AS org_id, o.slug, o.sso_ref,
       jighub_sso_whole_account(s.sso_connection_id, s.sso_only_org_id, s.user_id)::boolean AS whole_account
  FROM sessions s JOIN organizations o ON o.id = s.sso_only_org_id
 WHERE s.token_hash = $1 AND s.expires_at > now() AND s.last_seen_at > now() - interval '14 days';

-- Nadie abre sesión con la cuenta desactivada: se toma la fila para que una desactivación a la vez no se cuele.
-- name: LockActiveUser :one
SELECT id FROM users WHERE id = $1 AND disabled_at IS NULL AND quarantined_at IS NULL FOR SHARE;

-- name: TouchSession :exec
UPDATE sessions SET last_seen_at = now(), last_ip = $2 WHERE token_hash = $1;

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = $1;

-- name: PurgeSessions :execrows
DELETE FROM sessions WHERE expires_at <= now() OR last_seen_at <= now() - interval '14 days';

-- name: CreateCeremonyWithID :exec
INSERT INTO auth_ceremonies (id, kind, user_id, data, expires_at) VALUES ($1, $2, $3, $4, $5);

-- name: FirstOwner :one
SELECT u.* FROM users u ORDER BY u.created_at LIMIT 1;

-- name: SetUserLanguage :exec
UPDATE users SET language = $2 WHERE id = $1;
