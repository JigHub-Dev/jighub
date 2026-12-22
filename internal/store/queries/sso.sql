-- Inicio de sesión único por organización, OIDC y SAML (internal/sso, internal/accounts/sso.go, internal/accounts/saml.go, internal/auth/sso.go).

-- name: CreateSSOConnection :one
INSERT INTO sso_connections (id, org_id, protocol, name, issuer, client_id, client_secret_sealed, allowed_domains, default_role, jit_enabled, accepted_amr, session_hours, created_by)
VALUES ($1, $2, 'oidc', $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING *;

-- name: GetSSOConnection :one
SELECT * FROM sso_connections WHERE id = $1;

-- Una organización tiene una sola conexión, de OIDC o de SAML (índice único por org_id).
-- name: GetSSOConnectionOfOrg :one
SELECT * FROM sso_connections WHERE org_id = $1;

-- Cambia la configuración. `tested_at` lo decide quien llama: se borra si cambió algo que afecta a la entrada.
-- name: UpdateSSOConnection :one
UPDATE sso_connections SET name = $2, issuer = $3, client_id = $4, client_secret_sealed = $5, allowed_domains = $6,
       default_role = $7, jit_enabled = $8, accepted_amr = $9, session_hours = $10, tested_at = $11, updated_at = now()
 WHERE id = $1 RETURNING *;

-- name: SetSSOConnectionState :exec
UPDATE sso_connections SET state = $2, updated_at = now() WHERE id = $1;

-- name: MarkSSOConnectionTested :exec
UPDATE sso_connections SET tested_at = now() WHERE id = $1;

-- name: DeleteSSOConnection :execrows
DELETE FROM sso_connections WHERE id = $1;

-- Al borrar una conexión se van con ella las identidades que entraban por ella.
-- name: DeleteIdentitiesOfProvider :execrows
DELETE FROM identities WHERE provider = $1;

-- name: SetOrgRequireSSO :exec
UPDATE organizations SET require_sso = $2 WHERE id = $1;

-- Hay alguna conexión activa en toda la instalación (para mostrar el botón «Entrar con SSO»).
-- name: AnyActiveSSOConnection :one
SELECT EXISTS (
    SELECT 1 FROM sso_connections c
     WHERE c.state = 'active' AND (NOT sqlc.arg(admin_only)::boolean OR EXISTS (
         SELECT 1 FROM users u WHERE u.id = c.created_by AND u.is_instance_admin AND u.disabled_at IS NULL)));

-- Dominios de una organización.
-- name: CreateOrgDomain :one
INSERT INTO org_domains (org_id, domain, token, created_by) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: ListOrgDomains :many
SELECT * FROM org_domains WHERE org_id = $1 ORDER BY domain;

-- name: GetOrgDomain :one
SELECT * FROM org_domains WHERE id = $1 AND org_id = $2;

-- Marca el dominio como verificado (una sola vez). Si otra organización ya lo verificó, el índice único lo impide.
-- name: VerifyOrgDomain :execrows
UPDATE org_domains SET verified_at = now(), last_check_at = now(), last_check_error = '' WHERE id = $1 AND verified_at IS NULL;

-- name: RecordOrgDomainCheck :exec
UPDATE org_domains SET last_check_at = now(), last_check_error = $2 WHERE id = $1;

-- name: DeleteOrgDomain :execrows
DELETE FROM org_domains WHERE id = $1 AND org_id = $2;

-- Quita un dominio de la lista de dominios permitidos de la conexión de la organización.
-- name: RemoveDomainFromSSOConnection :exec
UPDATE sso_connections SET allowed_domains = array_remove(allowed_domains, $2::text), updated_at = now() WHERE org_id = $1;

-- ¿Quién ha verificado este dominio y tiene una conexión activa que lo admite? Es lo que resuelve «Entrar con SSO».
-- name: FindSSOForDomain :one
SELECT o.slug AS org_slug, o.name AS org_name, c.id AS connection_id
  FROM org_domains d
  JOIN organizations o ON o.id = d.org_id
  JOIN sso_connections c ON c.org_id = o.id AND c.state = 'active'
 WHERE d.domain = $1 AND d.verified_at IS NOT NULL AND $1::text = ANY (c.allowed_domains);

-- Dominios verificados de una organización.
-- name: ListVerifiedOrgDomains :many
SELECT domain FROM org_domains WHERE org_id = $1 AND verified_at IS NOT NULL ORDER BY domain;

-- Cuenta con ese correo (sin distinguir mayúsculas). El alta al primer acceso no vincula por correo: lo usa para avisar.
-- name: FindUserByEmailSSO :one
SELECT id FROM users WHERE lower(email) = lower($1) LIMIT 1;

-- name: FindUnclaimedMemberSSO :one
-- La cuenta de ese correo que la organización ya tiene como miembro (no dueña) y con la que todavía no puede entrar nadie: sin
-- passkey ni identidad, y sin nada fuera de la organización. Es la que dejó SCIM al dar de alta, o la que quedó sin identidad al
-- borrar la conexión. Cruza organizaciones: se consulta en mantenimiento.
SELECT u.id FROM users u
JOIN org_members m ON m.user_id = u.id AND m.org_id = sqlc.arg(org_id) AND m.role <> 'owner'
WHERE lower(u.email) = lower(sqlc.arg(email)::text) AND u.kind = 'person' AND NOT u.is_instance_admin AND u.disabled_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM identities i WHERE i.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM webauthn_credentials c WHERE c.user_id = u.id)
  AND NOT EXISTS (SELECT 1 FROM org_members o WHERE o.user_id = u.id AND o.org_id <> sqlc.arg(org_id))
  AND NOT EXISTS (SELECT 1 FROM project_roles_live r WHERE r.user_id = u.id AND r.org_id <> sqlc.arg(org_id))
LIMIT 1;

-- name: ScimDeactivatedInOrg :one
-- El proveedor de identidad dio de baja a esta persona en la organización y no la ha reactivado. La huella del correo cubre a
-- quien borró esa cuenta y vuelve con otra.
SELECT (EXISTS (
    SELECT 1 FROM scim_resources r WHERE r.org_id = sqlc.arg(org_id) AND r.user_id = sqlc.arg(user_id)::uuid AND r.kind = 'user' AND NOT r.active
) OR EXISTS (
    SELECT 1 FROM scim_bajas h
    JOIN users n ON n.id = sqlc.arg(user_id)::uuid
    WHERE h.org_id = sqlc.arg(org_id) AND h.lifted_at IS NULL AND h.email_hash = sha256(convert_to(lower(n.email), 'UTF8'))
))::boolean;

-- name: ScimDeactivatedForJoin :one
-- La cuenta, u otra con su correo, es de alguien a quien el proveedor de identidad dio de baja en la organización y no ha
-- reactivado. El correo cubre a quien vuelve con una cuenta nueva: la suya la creó el directorio y ya no puede entrar en ella.
SELECT (EXISTS (
    SELECT 1 FROM scim_resources r
    JOIN users b ON b.id = r.user_id
    JOIN users n ON n.id = sqlc.arg(user_id)::uuid
    WHERE r.org_id = sqlc.arg(org_id) AND r.kind = 'user' AND NOT r.active
      AND (b.id = n.id OR (coalesce(n.email, '') <> '' AND lower(n.email) IN (lower(b.email), lower(r.user_name))))
) OR EXISTS (
    -- La huella sobrevive a borrar la cuenta que se dio de baja.
    SELECT 1 FROM scim_bajas h
    JOIN users n ON n.id = sqlc.arg(user_id)::uuid
    WHERE h.org_id = sqlc.arg(org_id) AND h.lifted_at IS NULL AND h.email_hash = sha256(convert_to(lower(n.email), 'UTF8'))
))::boolean;

-- name: ScimMarcarBaja :execrows
-- Recuerda por su huella el correo de la cuenta y el userName del directorio. Cuenta las marcas que no estaban ya vigentes.
INSERT INTO scim_bajas (org_id, email_hash)
SELECT DISTINCT sqlc.arg(org_id)::uuid, sha256(convert_to(lower(e.correo), 'UTF8'))
FROM (SELECT u.email AS correo FROM users u WHERE u.id = sqlc.arg(user_id)::uuid
      UNION ALL SELECT sqlc.arg(user_name)::text) e
WHERE coalesce(e.correo, '') <> ''
ON CONFLICT (org_id, email_hash) DO UPDATE SET created_at = now(), lifted_at = NULL WHERE scim_bajas.lifted_at IS NOT NULL;

-- name: ScimLevantarBaja :exec
-- El proveedor la reactivó: la huella deja de cerrar el paso.
UPDATE scim_bajas h SET lifted_at = now()
WHERE h.org_id = sqlc.arg(org_id)::uuid AND h.lifted_at IS NULL AND h.email_hash IN (
    SELECT sha256(convert_to(lower(e.correo), 'UTF8'))
    FROM (SELECT u.email AS correo FROM users u WHERE u.id = sqlc.arg(user_id)::uuid
          UNION ALL SELECT sqlc.arg(user_name)::text) e
    WHERE e.correo IS NOT NULL);

-- name: ScimAnularInvitaciones :execrows
-- Los enlaces sin usar no van atados a un correo: cualquiera puede ser de la persona dada de baja.
UPDATE org_invitations SET revoked_at = now()
WHERE org_id = $1 AND used_at IS NULL AND revoked_at IS NULL AND expires_at > now();

-- Sesiones y retos con SSO.
-- Solo lo usa la sesión que nace del SSO (auth.openSession): queda valiendo para la organización de la conexión y para nada
-- más. Vincular desde una sesión entera usa MarkSessionSSOByToken, que no la recorta.
-- name: MarkSessionSSO :exec
UPDATE sessions SET sso_connection_id = $2, sso_at = now(), sso_only_org_id = $3 WHERE id = $1;

-- ¿Entrar por esta conexión abre la cuenta entera de la persona? (la instalación de una sola empresa; la nube no pregunta)
-- name: SSOWholeAccount :one
SELECT jighub_sso_whole_account(sqlc.arg(connection_id)::uuid, sqlc.arg(org_id)::uuid, sqlc.arg(user_id)::uuid)::boolean AS whole;

-- ¿Esa organización exige dos pasos y la persona no tiene cómo entrar a su cuenta entera? Sin passkey ni TOTP, sin otra
-- identidad que el SSO de esa organización, sin correo demostrado y sin nada en otra organización salvo su propio espacio
-- personal: ni miembro, ni en un equipo, ni con un rol en un proyecto (web/sso_alcance.go).
-- name: SSOOnlyWayIn :one
SELECT (EXISTS (SELECT 1 FROM organizations o WHERE o.id = sqlc.arg(org_id)::uuid AND o.require_strong_auth)
   AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = sqlc.arg(user_id)::uuid AND u.is_instance_admin)
   AND NOT EXISTS (SELECT 1 FROM webauthn_credentials w WHERE w.user_id = sqlc.arg(user_id)::uuid)
   AND NOT EXISTS (SELECT 1 FROM user_totp t WHERE t.user_id = sqlc.arg(user_id)::uuid AND t.confirmed_at IS NOT NULL)
   AND NOT EXISTS (SELECT 1 FROM identities i WHERE i.user_id = sqlc.arg(user_id)::uuid
                      AND NOT EXISTS (SELECT 1 FROM sso_connections c WHERE c.org_id = sqlc.arg(org_id)::uuid AND i.provider = 'sso:' || c.id::text))
   AND NOT EXISTS (SELECT 1 FROM account_emails a WHERE a.user_id = sqlc.arg(user_id)::uuid)
   AND NOT EXISTS (SELECT 1 FROM notification_prefs p WHERE p.user_id = sqlc.arg(user_id)::uuid AND p.email <> '')
   AND NOT EXISTS (SELECT 1 FROM organizations x WHERE x.id <> sqlc.arg(org_id)::uuid
                      AND NOT EXISTS (SELECT 1 FROM org_origins g WHERE g.organization_id = x.id AND g.personal AND g.created_by = sqlc.arg(user_id)::uuid)
                      AND (EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = x.id AND m.user_id = sqlc.arg(user_id)::uuid)
                        OR EXISTS (SELECT 1 FROM team_members tm WHERE tm.org_id = x.id AND tm.user_id = sqlc.arg(user_id)::uuid)
                        OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = x.id AND r.user_id = sqlc.arg(user_id)::uuid))))::boolean AS only_way;

-- name: MarkSessionSSOByToken :execrows
UPDATE sessions SET sso_connection_id = $2, sso_at = now() WHERE token_hash = $1 AND user_id = $3;

-- name: SetChallengeSSO :exec
UPDATE second_factor_challenges SET sso_connection_id = $2 WHERE id = $1;

-- ¿La política «exigir SSO» deja fuera a esta persona en esta organización con esta sesión? Solo cuenta si ella es miembro
-- y la sesión no es de otra persona (se pregunta por alguien con la sesión de quien pregunta); la sesión vale si entró por una
-- conexión activa de esa organización hace menos de `session_hours`. Una sesión que ya no está no vale. Los tokens y los
-- agentes no pasan por aquí: los tokens se autorizan aparte (SSOTokenShut, más abajo).
-- name: SSOBlocked :one
SELECT EXISTS (
    SELECT 1
      FROM organizations o
      JOIN org_members m ON m.org_id = o.id AND m.user_id = @user_id
      LEFT JOIN sessions s ON s.token_hash = @token_hash
     WHERE o.id = @org_id AND o.require_sso AND (s.user_id IS NULL OR s.user_id = @user_id)
       -- En la nube la política solo vale si la conexión la puso la administración: una ajena ya no deja entrar y
       -- exigirla dejaría fuera a los miembros.
       AND (NOT sqlc.arg(admin_only)::boolean OR EXISTS (
           SELECT 1 FROM sso_connections a JOIN users u ON u.id = a.created_by
            WHERE a.org_id = o.id AND u.is_instance_admin AND u.disabled_at IS NULL))
       AND NOT EXISTS (
           SELECT 1 FROM sso_connections c
            WHERE c.id = s.sso_connection_id AND c.org_id = o.id AND c.state = 'active'
              AND s.sso_at + (c.session_hours * interval '1 hour') > now())
);

-- Cuántas personas de la organización han entrado por la conexión.
-- name: ListSSOMembers :many
SELECT u.id, u.handle, u.display_name, m.role, i.last_login_at
  FROM identities i
  JOIN users u ON u.id = i.user_id
  JOIN org_members m ON m.user_id = u.id AND m.org_id = $2
 WHERE i.provider = $1 AND u.disabled_at IS NULL
 ORDER BY u.handle;

-- ¿Esta sesión es una sesión SSO reciente de esa organización? (para poder exigir SSO sin quedarse fuera)
-- name: HasSSOSession :one
SELECT EXISTS (
    SELECT 1 FROM sessions s JOIN sso_connections c ON c.id = s.sso_connection_id
     WHERE s.token_hash = @token_hash AND s.user_id = @user_id AND c.org_id = @org_id AND c.state = 'active'
       AND s.sso_at + (c.session_hours * interval '1 hour') > now()
);

-- ---- Autorizar tokens con SSO (docs/diseno/tokens-con-sso.md) ----

-- ¿Esta credencial (token personal, autorización OAuth o un token suyo) no vale en la organización? Solo si la organización
-- exige SSO y quien responde por ella es miembro: la persona o, para un agente personal, su responsable. Los agentes de la
-- organización y CI (políticas de confianza) no pasan por aquí. La autorización vale mientras la identidad y la conexión con
-- que se dio sigan ahí y la conexión esté activa.
-- name: SSOTokenShut :one
SELECT EXISTS (
    SELECT 1
      FROM users u
      JOIN organizations o ON o.id = sqlc.arg(org_id)::uuid AND o.require_sso
      JOIN org_members m ON m.org_id = o.id AND m.user_id = CASE WHEN u.kind = 'agent' THEN u.responsible_user_id ELSE u.id END
     WHERE u.id = sqlc.arg(user_id)::uuid
       AND NOT EXISTS (SELECT 1 FROM trust_policies p WHERE p.id = sqlc.arg(credential_id)::uuid)
       AND (NOT sqlc.arg(admin_only)::boolean OR EXISTS (
           SELECT 1 FROM sso_connections a JOIN users x ON x.id = a.created_by
            WHERE a.org_id = o.id AND x.is_instance_admin AND x.disabled_at IS NULL))
       AND NOT EXISTS (
           SELECT 1 FROM sso_token_authorizations z
             JOIN sso_connections c ON c.id = z.connection_id AND c.org_id = z.org_id AND c.state = 'active'
             JOIN identities i ON i.id = z.identity_id AND i.user_id = z.user_id AND i.provider = 'sso:' || c.id::text
            WHERE z.org_id = o.id AND z.user_id = m.user_id
              AND (z.token_id = sqlc.arg(credential_id)::uuid OR z.grant_id = sqlc.arg(credential_id)::uuid
                   OR z.grant_id = (SELECT t.grant_id FROM oauth_tokens t WHERE t.id = sqlc.arg(credential_id)::uuid)))
)::boolean AS shut;

-- Las organizaciones de la persona que exigen SSO: en las que sus credenciales necesitan autorización.
-- name: ListSSOGatedOrgs :many
SELECT o.id, o.slug, o.name, o.sso_ref
  FROM organizations o
  JOIN org_members m ON m.org_id = o.id AND m.user_id = sqlc.arg(user_id)::uuid
 WHERE o.require_sso
   AND (NOT sqlc.arg(admin_only)::boolean OR EXISTS (
       SELECT 1 FROM sso_connections a JOIN users x ON x.id = a.created_by
        WHERE a.org_id = o.id AND x.is_instance_admin AND x.disabled_at IS NULL))
 ORDER BY o.name, o.slug;

-- Las aplicaciones y sesiones de terminal o de jig que actúan por la persona o por un agente suyo y siguen vivas. Los runners
-- son de la organización y no entran.
-- name: ListSSOGrantCredentials :many
SELECT g.id, a.name AS app, g.machine, u.handle, g.created_at, g.last_used_at
  FROM oauth_grants g
  JOIN oauth_apps a ON a.id = g.app_id
  JOIN users u ON u.id = g.user_id
 WHERE (u.id = sqlc.arg(person)::uuid OR (u.kind = 'agent' AND u.responsible_user_id = sqlc.arg(person)::uuid))
   AND g.revoked_at IS NULL AND g.runner_id IS NULL
   AND EXISTS (SELECT 1 FROM oauth_tokens t WHERE t.grant_id = g.id AND t.revoked_at IS NULL AND t.expires_at > now())
 ORDER BY g.created_at DESC, g.id;

-- Las autorizaciones que hoy valen. Se lee fila por organización: la seguridad por filas recorta a la de la petición.
-- name: ListSSOTokenAuthorizations :many
SELECT z.org_id, coalesce(z.token_id, z.grant_id)::uuid AS credential_id, z.created_at
  FROM sso_token_authorizations z
  JOIN sso_connections c ON c.id = z.connection_id AND c.org_id = z.org_id AND c.state = 'active'
  JOIN identities i ON i.id = z.identity_id AND i.user_id = z.user_id AND i.provider = 'sso:' || c.id::text
 WHERE z.user_id = sqlc.arg(user_id)::uuid;

-- Autoriza solo si la sesión es, ahora mismo, una sesión SSO vigente de la organización y la persona tiene esa identidad.
-- name: AuthorizeSSOToken :execrows
INSERT INTO sso_token_authorizations (org_id, user_id, token_id, grant_id, identity_id, connection_id, created_ip)
SELECT c.org_id, s.user_id, sqlc.narg(token_id)::uuid, sqlc.narg(grant_id)::uuid, i.id, c.id, sqlc.arg(created_ip)::text
  FROM sessions s
  JOIN sso_connections c ON c.id = s.sso_connection_id AND c.org_id = sqlc.arg(org_id)::uuid AND c.state = 'active'
  JOIN identities i ON i.user_id = s.user_id AND i.provider = 'sso:' || c.id::text
 WHERE s.token_hash = sqlc.arg(token_hash) AND s.user_id = sqlc.arg(user_id)::uuid
   AND s.sso_at + (c.session_hours * interval '1 hour') > now()
 ORDER BY i.last_login_at DESC NULLS LAST
 LIMIT 1
ON CONFLICT DO NOTHING;

-- name: WithdrawSSOTokenAuthorization :execrows
DELETE FROM sso_token_authorizations
 WHERE org_id = sqlc.arg(org_id)::uuid AND user_id = sqlc.arg(user_id)::uuid
   AND (token_id = sqlc.arg(credential_id)::uuid OR grant_id = sqlc.arg(credential_id)::uuid);

-- ---- SAML 2.0 ----

-- name: CreateSAMLConnection :one
INSERT INTO sso_connections (id, org_id, protocol, name, issuer, client_id, client_secret_sealed, allowed_domains, default_role, jit_enabled, accepted_amr,
                             session_hours, created_by, saml_sso_url, saml_idp_certs, saml_metadata_url, saml_attr_email, saml_attr_name,
                             saml_sign_requests, saml_idp_initiated, saml_sp_key_sealed, saml_sp_cert, saml_sp_cert_expires)
VALUES (@id, @org_id, 'saml', @name, @issuer, '', ''::bytea, @allowed_domains, @default_role, @jit_enabled, @accepted_amr,
        @session_hours, @created_by, @saml_sso_url, @saml_idp_certs, @saml_metadata_url, @saml_attr_email, @saml_attr_name,
        @saml_sign_requests, @saml_idp_initiated, @saml_sp_key_sealed, @saml_sp_cert, @saml_sp_cert_expires)
RETURNING *;

-- Cambia la configuración de una conexión SAML. `tested_at` lo decide quien llama: se borra si cambió algo que afecta a la entrada.
-- name: UpdateSAMLConnection :one
UPDATE sso_connections SET name = @name, allowed_domains = @allowed_domains, default_role = @default_role, jit_enabled = @jit_enabled,
       accepted_amr = @accepted_amr, session_hours = @session_hours, saml_sso_url = @saml_sso_url, saml_idp_certs = @saml_idp_certs,
       saml_metadata_url = @saml_metadata_url, saml_attr_email = @saml_attr_email, saml_attr_name = @saml_attr_name,
       saml_sign_requests = @saml_sign_requests, saml_idp_initiated = @saml_idp_initiated, tested_at = @tested_at, updated_at = now()
 WHERE id = @id AND protocol = 'saml' RETURNING *;

-- Rotación del certificado del SP en dos pasos: primero se prepara el siguiente (ya va en los metadatos), luego se activa.
-- name: SetSAMLNextKey :exec
UPDATE sso_connections SET saml_sp_next_key_sealed = @key, saml_sp_next_cert = @cert, saml_sp_next_expires = @expires, updated_at = now()
 WHERE id = @id AND protocol = 'saml';

-- name: DiscardSAMLNextKey :exec
UPDATE sso_connections SET saml_sp_next_key_sealed = ''::bytea, saml_sp_next_cert = '', saml_sp_next_expires = NULL, updated_at = now()
 WHERE id = @id AND protocol = 'saml';

-- Pasa el siguiente a ser el actual. Cambia lo que ve el proveedor, así que la conexión vuelve a pedir una entrada de prueba.
-- name: PromoteSAMLNextKey :execrows
UPDATE sso_connections SET saml_sp_key_sealed = saml_sp_next_key_sealed, saml_sp_cert = saml_sp_next_cert, saml_sp_cert_expires = saml_sp_next_expires,
       saml_sp_next_key_sealed = ''::bytea, saml_sp_next_cert = '', saml_sp_next_expires = NULL, tested_at = NULL, updated_at = now()
 WHERE id = @id AND protocol = 'saml' AND saml_sp_next_cert <> '';

-- Anti-replay: una aserción solo vale una vez. Devuelve 0 filas si ya se había visto.
-- name: ConsumeSAMLAssertion :execrows
INSERT INTO sso_saml_assertions (connection_id, org_id, assertion_id, expires_at)
VALUES (@connection_id, @org_id, @assertion_id, @expires_at)
ON CONFLICT (connection_id, assertion_id) DO NOTHING;

-- name: PurgeSAMLAssertions :exec
DELETE FROM sso_saml_assertions WHERE expires_at < now();

-- La organización de una dirección /sso/{ref}/….
-- name: GetOrgBySSORef :one
SELECT * FROM organizations WHERE sso_ref = $1;

-- Sube la generación de la clave de la dirección de entrada: la anterior deja de valer.
-- name: RotateSSOEntryKey :exec
UPDATE organizations SET sso_key_gen = sso_key_gen + 1 WHERE id = $1;

-- name: SetSSOConnectionCreator :exec
UPDATE sso_connections SET created_by = $2 WHERE id = $1;

-- En la nube: cierra las sesiones que entraron por una conexión que no puso la administración, de las cuentas que tienen
-- otra forma de entrar (a quien solo tiene esa no se le quita la que ya tiene abierta).
-- name: DeleteSessionsOfClosedSSO :execrows
DELETE FROM sessions s USING sso_connections c
 WHERE s.sso_connection_id = c.id
   AND NOT EXISTS (SELECT 1 FROM users a WHERE a.id = c.created_by AND a.is_instance_admin AND a.disabled_at IS NULL)
   AND (EXISTS (SELECT 1 FROM webauthn_credentials w WHERE w.user_id = s.user_id)
        OR EXISTS (SELECT 1 FROM identities i WHERE i.user_id = s.user_id AND i.provider NOT LIKE 'sso:%'));

-- Cuentas que solo pueden entrar por una conexión que no puso la administración: se quedan sin forma de entrar.
-- name: ListHandlesOnlyInClosedSSO :many
SELECT u.handle FROM users u
 WHERE u.disabled_at IS NULL AND EXISTS (SELECT 1 FROM identities i WHERE i.user_id = u.id AND i.provider LIKE 'sso:%')
   AND NOT EXISTS (SELECT 1 FROM webauthn_credentials w WHERE w.user_id = u.id)
   AND NOT EXISTS (
       SELECT 1 FROM identities o WHERE o.user_id = u.id AND (o.provider NOT LIKE 'sso:%' OR EXISTS (
           SELECT 1 FROM sso_connections c JOIN users a ON a.id = c.created_by
            WHERE o.provider = 'sso:' || c.id::text AND a.is_instance_admin AND a.disabled_at IS NULL)))
 ORDER BY u.handle;
