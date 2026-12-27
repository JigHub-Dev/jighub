-- Servidor OAuth 2.1 de jighub (internal/oauthsrv): aplicaciones, autorizaciones, códigos, tokens y política por organización.

-- ---- aplicaciones ----

-- name: CreateOAuthApp :one
INSERT INTO oauth_apps (client_id, name, description, homepage_url, owner_user_id, owner_org_id, dynamic, registered_ip, confidential,
                        secret_hash, secret_hint, redirect_uris, scopes, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) RETURNING *;

-- name: GetOAuthApp :one
SELECT * FROM oauth_apps WHERE id = $1;

-- La aplicación de una cuenta suspendida, o de una organización suspendida, no existe mientras dure, y tampoco la retirada de
-- la instalación (app_withdrawals): ni se autoriza ni canjea.
-- name: GetOAuthAppByClientID :one
SELECT * FROM oauth_apps a WHERE a.client_id = $1
  AND NOT EXISTS (SELECT 1 FROM account_suspensions s WHERE s.user_id = a.owner_user_id OR s.hidden->'closed' @> to_jsonb(a.owner_org_id))
  AND NOT EXISTS (SELECT 1 FROM app_withdrawals w WHERE w.app_id = a.id);

-- La retirada de la instalación sigue teniendo logo y se puede denunciar: solo deja de autorizar y canjear.
-- name: GetOAuthAppAunqueRetirada :one
SELECT * FROM oauth_apps a WHERE a.client_id = $1
  AND NOT EXISTS (SELECT 1 FROM account_suspensions s WHERE s.user_id = a.owner_user_id OR s.hidden->'closed' @> to_jsonb(a.owner_org_id));

-- name: UpdateOAuthApp :one
UPDATE oauth_apps SET name = $2, description = $3, homepage_url = $4, redirect_uris = $5, scopes = $6, updated_at = now()
WHERE id = $1 RETURNING *;

-- name: SetOAuthAppLogo :exec
UPDATE oauth_apps SET logo = $2, logo_type = $3, logo_clean = true, updated_at = now() WHERE id = $1;

-- name: CleanOAuthAppLogo :exec
-- Un logo guardado antes de recodificarlos: se sustituye solo si nadie lo cambió entre tanto.
UPDATE oauth_apps SET logo = sqlc.arg(clean), logo_type = sqlc.arg(logo_type), logo_clean = true
WHERE id = sqlc.arg(id) AND logo = sqlc.arg(old);

-- El anterior sigue valiendo un día; rotar otra vez lo descarta.
-- name: RotateOAuthAppSecret :exec
UPDATE oauth_apps SET previous_secret_hash = secret_hash, previous_secret_until = now() + interval '24 hours', secret_hash = $2, secret_hint = $3, secret_rotated_at = now(), updated_at = now() WHERE id = $1 AND confidential;

-- name: DeleteOAuthApp :execrows
DELETE FROM oauth_apps WHERE id = $1;

-- name: ListOAuthAppsOfUser :many
SELECT * FROM oauth_apps WHERE owner_user_id = $1 ORDER BY name, id;

-- name: ListOAuthAppsOfOrg :many
SELECT * FROM oauth_apps WHERE owner_org_id = $1 ORDER BY name, id;

-- Antes de contar contra un tope e insertar: quien cuenta lo mismo espera a que termine. subject dice qué se cuenta.
-- name: LockOAuthQuota :exec
SELECT pg_advisory_xact_lock(hashtextextended('jighub:oauth:' || current_schema() || ':' || sqlc.arg(subject)::text, 0));

-- name: CountOAuthAppsOfUser :one
SELECT count(*)::int FROM oauth_apps WHERE owner_user_id = $1;

-- name: CountOAuthAppsOfOrg :one
SELECT count(*)::int FROM oauth_apps WHERE owner_org_id = $1;

-- Cuántas personas tienen autorizada la aplicación.
-- name: CountOAuthAppUsers :one
SELECT count(DISTINCT user_id)::int FROM oauth_grants WHERE app_id = $1 AND revoked_at IS NULL;

-- name: CountRecentDynamicOAuthApps :one
-- key es la clave de la dirección (tope.OriginKey): la IPv4 o el /64 de una IPv6.
SELECT count(*)::int FROM oauth_apps
WHERE dynamic AND created_at > now() - interval '1 hour'
  AND CASE WHEN pg_input_is_valid(registered_ip, 'inet') AND family(registered_ip::inet) = 6
      THEN network(set_masklen(registered_ip::inet, 64))::text ELSE registered_ip END = sqlc.arg(key)::text;

-- name: CountDynamicOAuthApps :one
SELECT count(*)::int FROM oauth_apps WHERE dynamic;

-- Un cliente dinámico que nadie autorizó en 30 días se borra: el registro abierto no deja basura.
-- name: PruneDynamicOAuthApps :exec
DELETE FROM oauth_apps a
WHERE a.dynamic AND a.created_at < now() - interval '30 days'
  AND NOT EXISTS (SELECT 1 FROM oauth_grants g WHERE g.app_id = a.id AND g.revoked_at IS NULL);

-- ---- códigos de autorización ----

-- name: CreateOAuthCode :one
INSERT INTO oauth_codes (code_hash, app_id, user_id, scopes, org_ids, project_ids, resource, redirect_uri, code_challenge, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING *;

-- name: GetOAuthCodeForUpdate :one
SELECT * FROM oauth_codes WHERE code_hash = $1 FOR UPDATE;

-- name: UseOAuthCode :exec
UPDATE oauth_codes SET used_at = now(), grant_id = $2 WHERE id = $1;

-- name: PruneOAuthCodes :exec
DELETE FROM oauth_codes WHERE expires_at < now() - interval '1 day';

-- ---- autorizaciones ----

-- name: CreateOAuthGrant :one
INSERT INTO oauth_grants (app_id, user_id, scopes, org_ids, project_ids, resource) VALUES ($1, $2, $3, $4, $5, $6) RETURNING *;

-- name: GetOAuthGrant :one
SELECT * FROM oauth_grants WHERE id = $1;

-- name: ListOAuthGrantsOfUser :many
SELECT g.*, (SELECT max(k.expires_at) FROM oauth_tokens k WHERE k.grant_id = g.id AND k.revoked_at IS NULL)::timestamptz AS tokens_until,
       a.name AS app_name, a.client_id AS app_client_id, a.homepage_url AS app_homepage_url, a.dynamic AS app_dynamic,
       a.owner_user_id AS app_owner_user_id, a.owner_org_id AS app_owner_org_id,
       (a.logo IS NOT NULL)::boolean AS app_has_logo
FROM oauth_grants g JOIN oauth_apps a ON a.id = g.app_id
WHERE g.user_id = $1 AND g.revoked_at IS NULL AND NOT a.builtin -- las máquinas de jig tienen su pantalla (maquinas.sql)
ORDER BY g.created_at DESC, g.id;

-- name: RevokeOAuthGrant :execrows
UPDATE oauth_grants SET revoked_at = now(), revoked_by = $2, revoked_reason = $3 WHERE id = $1 AND revoked_at IS NULL;

-- Deja a lo sumo $3 autorizaciones vivas de una persona para una aplicación: revoca las más viejas.
-- name: TrimOAuthGrants :execrows
UPDATE oauth_grants SET revoked_at = now(), revoked_reason = 'demasiadas autorizaciones de esta aplicación'
WHERE id IN (SELECT x.id FROM oauth_grants x WHERE x.app_id = $1 AND x.user_id = $2 AND x.revoked_at IS NULL ORDER BY x.created_at DESC OFFSET $3);

-- name: TouchOAuthGrant :exec
UPDATE oauth_grants SET last_used_at = now(), last_used_ip = $2
WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute');

-- ---- tokens ----

-- name: CreateOAuthToken :one
INSERT INTO oauth_tokens (grant_id, kind, token_hash, scopes, expires_at) VALUES ($1, $2, $3, $4, $5) RETURNING *;

-- Lo que hace falta para autenticar un token de acceso: el token, su autorización, la aplicación y la persona.
-- name: GetOAuthAccessToken :one
SELECT t.id AS token_id, t.scopes AS token_scopes, t.created_at AS token_created_at, t.expires_at AS token_expires_at,
       g.id AS grant_id, g.scopes AS grant_scopes, g.org_ids, g.project_ids, g.resource, g.created_at AS grant_created_at,
       a.id AS app_id, a.name AS app_name, a.owner_org_id AS app_owner_org_id, a.scopes AS app_scopes,
       a.dynamic AS app_dynamic,
       u.id AS user_id, u.handle, u.kind AS user_kind, u.is_instance_admin AS user_admin
FROM oauth_tokens t
JOIN oauth_grants g ON g.id = t.grant_id
JOIN oauth_apps a ON a.id = g.app_id
JOIN users u ON u.id = g.user_id
WHERE t.token_hash = $1 AND t.kind = 'access' AND t.revoked_at IS NULL AND t.expires_at > now()
  AND g.revoked_at IS NULL AND u.disabled_at IS NULL AND u.quarantined_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM users o WHERE o.id = a.owner_user_id AND o.quarantined_at IS NOT NULL)
  AND NOT EXISTS (SELECT 1 FROM account_suspensions s WHERE s.user_id = a.owner_user_id OR s.hidden->'closed' @> to_jsonb(a.owner_org_id))
  AND NOT EXISTS (SELECT 1 FROM app_withdrawals w WHERE w.app_id = a.id);

-- La autorización con la que se dejó algo pedido, mientras siga viva: las condiciones de GetOAuthAccessToken y, en lugar del
-- token de entonces, que le quede alguno que valga (el de refresco sin canjear o el de acceso).
-- name: GetOAuthLiveGrant :one
SELECT g.scopes AS grant_scopes, g.org_ids, g.project_ids, g.resource, g.created_at AS grant_created_at,
       a.id AS app_id, a.scopes AS app_scopes, a.dynamic AS app_dynamic
FROM oauth_grants g
JOIN oauth_apps a ON a.id = g.app_id
JOIN users u ON u.id = g.user_id
WHERE g.id = sqlc.arg(id) AND g.user_id = sqlc.arg(user_id) AND g.revoked_at IS NULL
  AND u.kind <> 'agent' AND u.disabled_at IS NULL AND u.quarantined_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM users o WHERE o.id = a.owner_user_id AND o.quarantined_at IS NOT NULL)
  AND NOT EXISTS (SELECT 1 FROM account_suspensions s WHERE s.user_id = a.owner_user_id OR s.hidden->'closed' @> to_jsonb(a.owner_org_id))
  AND NOT EXISTS (SELECT 1 FROM app_withdrawals w WHERE w.app_id = a.id)
  AND EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.grant_id = g.id AND t.revoked_at IS NULL AND t.expires_at > now()
              AND (t.kind = 'access' OR t.used_at IS NULL));

-- Un token de refresco con su autorización y su aplicación, bloqueado para canjearlo sin carreras.
-- name: GetOAuthRefreshForUpdate :one
SELECT t.id AS token_id, t.scopes AS token_scopes, t.expires_at AS token_expires_at, t.used_at AS token_used_at, t.revoked_at AS token_revoked_at,
       g.id AS grant_id, g.scopes AS grant_scopes, g.created_at AS grant_created_at, g.revoked_at AS grant_revoked_at, g.user_id, g.app_id,
       g.resource
FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id
WHERE t.token_hash = $1 AND t.kind = 'refresh'
  AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = g.user_id AND u.quarantined_at IS NOT NULL)
FOR UPDATE OF t;

-- Quien refresca toma las filas en el mismo orden que quien corta un acceso o revoca (runner, autorización, token) y antes de
-- bloquear su token: en otro orden los dos se esperan y uno muere por abrazo mortal.
-- name: LockRunnerOfRefresh :exec
SELECT r.id FROM runners r
WHERE r.id = (SELECT g.runner_id FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id WHERE t.token_hash = $1 AND t.kind = 'refresh')
FOR NO KEY UPDATE;

-- name: LockGrantOfRefresh :exec
SELECT g.id FROM oauth_grants g
WHERE g.id = (SELECT t.grant_id FROM oauth_tokens t WHERE t.token_hash = $1 AND t.kind = 'refresh')
FOR NO KEY UPDATE;

-- name: UseOAuthRefresh :exec
UPDATE oauth_tokens SET used_at = now() WHERE id = $1;

-- Para revocar (RFC 7009) e introspeccionar (RFC 7662): cualquier token por su huella, de cualquier clase.
-- name: GetOAuthTokenByHash :one
SELECT t.id AS token_id, t.kind, t.scopes AS token_scopes, t.created_at AS token_created_at, t.expires_at AS token_expires_at,
       t.used_at AS token_used_at, t.revoked_at AS token_revoked_at,
       g.id AS grant_id, g.scopes AS grant_scopes, g.resource, g.revoked_at AS grant_revoked_at, g.user_id, g.app_id,
       u.handle, u.disabled_at AS user_disabled_at
FROM oauth_tokens t JOIN oauth_grants g ON g.id = t.grant_id JOIN users u ON u.id = g.user_id
WHERE t.token_hash = $1 AND u.quarantined_at IS NULL;

-- name: RevokeOAuthToken :exec
UPDATE oauth_tokens SET revoked_at = now() WHERE id = $1 AND revoked_at IS NULL;

-- name: RevokeOAuthTokensOfGrant :exec
UPDATE oauth_tokens SET revoked_at = now() WHERE grant_id = $1 AND revoked_at IS NULL;

-- name: TouchOAuthToken :exec
UPDATE oauth_tokens SET last_used_at = now() WHERE id = $1 AND (last_used_at IS NULL OR last_used_at < now() - interval '1 minute');

-- name: PruneOAuthTokens :exec
DELETE FROM oauth_tokens WHERE expires_at < now() - interval '1 day';

-- ---- política de la organización ----

-- name: GetOAuthOrgSettings :one
SELECT * FROM oauth_org_settings WHERE org_id = $1;

-- name: SetOAuthOrgApproval :exec
INSERT INTO oauth_org_settings (org_id, require_approval, updated_by, updated_at) VALUES ($1, $2, $3, now())
ON CONFLICT (org_id) DO UPDATE SET require_approval = EXCLUDED.require_approval, updated_by = EXCLUDED.updated_by, updated_at = now();

-- name: ListOAuthOrgApps :many
SELECT * FROM oauth_org_apps WHERE org_id = $1 ORDER BY app_name, approved_at;

-- name: ApproveOAuthOrgApp :exec
INSERT INTO oauth_org_apps (org_id, app_id, approved_by, app_name, client_id, scopes) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (org_id, app_id) DO UPDATE SET approved_by = EXCLUDED.approved_by, approved_at = now(), app_name = EXCLUDED.app_name, scopes = EXCLUDED.scopes;

-- name: UnapproveOAuthOrgApp :execrows
DELETE FROM oauth_org_apps WHERE org_id = $1 AND app_id = $2;

-- Las organizaciones que exigen aprobación y no aprobaron esta aplicación (ni es suya): lo que la aplicación no puede tocar.
-- Solo ve las que el contexto de la petición deja ver (la fijada, o todas en mantenimiento).
-- name: OAuthOrgsRequiringApproval :many
SELECT org_id FROM oauth_org_settings WHERE require_approval;

-- name: OAuthDeniedOrgsForApp :many
SELECT s.org_id FROM oauth_org_settings s
WHERE s.require_approval
  AND NOT EXISTS (SELECT 1 FROM oauth_org_apps x WHERE x.org_id = s.org_id AND x.app_id = $1)
  AND NOT EXISTS (SELECT 1 FROM oauth_apps p WHERE p.id = $1 AND p.owner_org_id = s.org_id);
