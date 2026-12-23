-- Duración máxima de la sesión para lo de una organización y correo solo a sus dominios verificados
-- (internal/accounts/sesion_y_correo.go).

-- name: SetOrgSessionMaxHours :exec
UPDATE organizations SET session_max_hours = sqlc.arg(hours)::int WHERE id = sqlc.arg(org_id)::uuid;

-- ¿Está la sesión pasada para esta organización? Solo cuenta si la persona es miembro o tiene un rol en un proyecto suyo y
-- la sesión no es de otra (se pregunta por alguien con la sesión de quien pregunta). La edad se cuenta desde la última vez
-- que demostró quién es: al entrar, al confirmar que es ella o al entrar por el SSO de esta organización (el de otra no).
-- Una sesión que ya no está no vale.
-- name: SessionTooOld :one
SELECT EXISTS (
    SELECT 1
      FROM organizations o
      LEFT JOIN sessions s ON s.token_hash = sqlc.arg(token_hash)::bytea
     WHERE o.id = sqlc.arg(org_id)::uuid AND o.session_max_hours > 0
       AND (s.user_id IS NULL OR s.user_id = sqlc.arg(user_id)::uuid)
       AND (EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = o.id AND m.user_id = sqlc.arg(user_id)::uuid)
            OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = o.id AND r.user_id = sqlc.arg(user_id)::uuid))
       AND (s.user_id IS NULL OR GREATEST(s.created_at, s.confirmed_at, CASE WHEN EXISTS (
                SELECT 1 FROM sso_connections c WHERE c.id = s.sso_connection_id AND c.org_id = o.id AND c.state = 'active') THEN s.sso_at END)
            <= now() - (o.session_max_hours * interval '1 hour'))
)::boolean AS pasada;

-- ¿Demostró quién es, en esta sesión, hace menos de `hours` horas? Para no dejar fuera a quien pone el límite.
-- name: SessionProvedWithin :one
SELECT EXISTS (
    SELECT 1 FROM sessions s
     WHERE s.token_hash = sqlc.arg(token_hash)::bytea AND s.user_id = sqlc.arg(user_id)::uuid
       AND GREATEST(s.created_at, s.confirmed_at, CASE WHEN EXISTS (
                SELECT 1 FROM sso_connections c WHERE c.id = s.sso_connection_id AND c.org_id = sqlc.arg(org_id)::uuid AND c.state = 'active') THEN s.sso_at END)
           > now() - (sqlc.arg(hours)::int * interval '1 hour')
)::boolean AS reciente;

-- name: SetOrgMailVerifiedDomainsOnly :exec
UPDATE organizations SET mail_verified_domains_only = sqlc.arg(activa)::boolean WHERE id = sqlc.arg(org_id)::uuid;

-- A qué dirección van los avisos de una cuenta: la de avisos o, si no hay, la de la cuenta.
-- name: GetNoticeAddress :one
SELECT COALESCE(NULLIF(pr.email, ''), u.email, '')::text AS email
  FROM users u LEFT JOIN notification_prefs pr ON pr.user_id = u.id
 WHERE u.id = sqlc.arg(user_id)::uuid;

-- name: AddressInOrgDomain :one
SELECT EXISTS (
    SELECT 1 FROM org_domains d
     WHERE d.org_id = sqlc.arg(org_id)::uuid AND d.verified_at IS NOT NULL
       AND d.domain = lower(split_part(sqlc.arg(address)::text, '@', 2))
)::boolean AS dentro;

-- Las organizaciones cuyos avisos no pueden ir a esa dirección. `tied`: la cuenta es miembro o tiene un rol allí; a quien
-- no, solo se le retiene lo de los proyectos que no son públicos.
-- name: ListOrgsHoldingMail :many
SELECT o.id, o.slug,
       (EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = o.id AND m.user_id = sqlc.arg(user_id)::uuid)
        OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.org_id = o.id AND r.user_id = sqlc.arg(user_id)::uuid))::boolean AS tied
  FROM organizations o
 WHERE o.mail_verified_domains_only
   AND NOT EXISTS (SELECT 1 FROM org_domains d WHERE d.org_id = o.id AND d.verified_at IS NOT NULL
                   AND d.domain = lower(split_part(sqlc.arg(address)::text, '@', 2)));
