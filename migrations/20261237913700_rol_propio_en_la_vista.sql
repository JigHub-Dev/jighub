-- +goose Up
-- La vista de accesos vigentes dice también el rol propio, para que lo que resuelve permisos no lea project_roles a secas.
-- Los permisos sueltos acaban con el plazo principal: vencido, la columna es nula aunque quede un rol de reserva.
-- jighub:compatible: las columnas de antes no cambian; se añade una al final
CREATE OR REPLACE VIEW project_roles_live WITH (security_invoker = true) AS
SELECT r.id, r.org_id, r.project_id, r.user_id, r.team_id,
    (CASE WHEN r.expires_at IS NULL OR r.expires_at > statement_timestamp() THEN r.role
          WHEN r.fallback_role IS NOT NULL AND (r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp()) THEN r.fallback_role
          ELSE r.fallback2_role END)::text AS role,
    r.created_by, r.created_at,
    (CASE WHEN r.expires_at IS NULL OR r.expires_at > statement_timestamp() THEN r.expires_at
          WHEN r.fallback_role IS NOT NULL AND (r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp()) THEN r.fallback_expires_at
          ELSE r.fallback2_expires_at END)::timestamptz AS expires_at,
    r.expires_set_by,
    coalesce(CASE WHEN r.expires_at IS NULL OR r.expires_at > statement_timestamp() THEN r.fallback_role
                  WHEN r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp() THEN r.fallback2_role END, '')::text AS next_role,
    (CASE WHEN r.expires_at IS NULL OR r.expires_at > statement_timestamp() THEN r.custom_role_id END)::uuid AS custom_role_id
FROM project_roles r
WHERE (r.expires_at IS NULL OR r.expires_at > statement_timestamp()
    OR r.fallback_role IS NOT NULL AND (r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp())
    OR r.fallback2_role IS NOT NULL AND (r.fallback2_expires_at IS NULL OR r.fallback2_expires_at > statement_timestamp()))
  AND NOT EXISTS (SELECT 1 FROM org_blocks b WHERE b.org_id = r.org_id
    AND (b.user_id = r.user_id OR b.user_id = (SELECT u.responsible_user_id FROM users u WHERE u.id = r.user_id)));

-- +goose Down
-- Se queda la columna, vacía: quitarla pediría borrar la vista y lo que depende de ella.
CREATE OR REPLACE VIEW project_roles_live WITH (security_invoker = true) AS
SELECT r.id, r.org_id, r.project_id, r.user_id, r.team_id,
    (CASE WHEN r.expires_at IS NULL OR r.expires_at > statement_timestamp() THEN r.role
          WHEN r.fallback_role IS NOT NULL AND (r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp()) THEN r.fallback_role
          ELSE r.fallback2_role END)::text AS role,
    r.created_by, r.created_at,
    (CASE WHEN r.expires_at IS NULL OR r.expires_at > statement_timestamp() THEN r.expires_at
          WHEN r.fallback_role IS NOT NULL AND (r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp()) THEN r.fallback_expires_at
          ELSE r.fallback2_expires_at END)::timestamptz AS expires_at,
    r.expires_set_by,
    coalesce(CASE WHEN r.expires_at IS NULL OR r.expires_at > statement_timestamp() THEN r.fallback_role
                  WHEN r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp() THEN r.fallback2_role END, '')::text AS next_role,
    NULL::uuid AS custom_role_id
FROM project_roles r
WHERE (r.expires_at IS NULL OR r.expires_at > statement_timestamp()
    OR r.fallback_role IS NOT NULL AND (r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp())
    OR r.fallback2_role IS NOT NULL AND (r.fallback2_expires_at IS NULL OR r.fallback2_expires_at > statement_timestamp()))
  AND NOT EXISTS (SELECT 1 FROM org_blocks b WHERE b.org_id = r.org_id
    AND (b.user_id = r.user_id OR b.user_id = (SELECT u.responsible_user_id FROM users u WHERE u.id = r.user_id)));
