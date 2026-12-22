-- +goose Up
-- Vetado es vetado: quien la organización vetó (org_blocks), y sus agentes, no recibe rol en ninguno de sus proyectos ni entra
-- en ella o en sus equipos, venga por donde venga. Va en la base para que ningún camino se escape; el corte de lo que ya
-- tenía lo hace quien veta (internal/accounts/directorio.go).

-- +goose StatementBegin
CREATE FUNCTION jighub_vetada(org uuid, cuenta uuid) RETURNS boolean LANGUAGE sql STABLE SET search_path FROM CURRENT AS $$
    SELECT EXISTS (SELECT 1 FROM org_blocks b WHERE b.org_id = org
        AND (b.user_id = cuenta OR b.user_id = (SELECT u.responsible_user_id FROM users u WHERE u.id = cuenta)))
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION jighub_no_vetada() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF NEW.user_id IS NOT NULL AND jighub_vetada(NEW.org_id, NEW.user_id)
       -- A quien ya consta como miembro (vetada de antes y sumada a mano) se le puede cambiar el rol.
       AND (TG_TABLE_NAME <> 'org_members' OR NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = NEW.org_id AND m.user_id = NEW.user_id)) THEN
        RAISE EXCEPTION 'jighub: la cuenta está vetada en la organización' USING ERRCODE = 'check_violation', CONSTRAINT = 'jighub_vetada';
    END IF;
    RETURN NEW;
END
$$;
-- +goose StatementEnd

-- jighub:compatible: sin filas en org_blocks no rechaza nada; con ellas, solo dar acceso a quien está vetado
CREATE TRIGGER jighub_vetada BEFORE INSERT ON project_roles FOR EACH ROW EXECUTE FUNCTION jighub_no_vetada();
-- jighub:compatible: igual que el de project_roles
CREATE TRIGGER jighub_vetada BEFORE INSERT ON team_members FOR EACH ROW EXECUTE FUNCTION jighub_no_vetada();
-- jighub:compatible: igual que el de project_roles
CREATE TRIGGER jighub_vetada BEFORE INSERT ON org_members FOR EACH ROW EXECUTE FUNCTION jighub_no_vetada();

-- Y lo que hubiera de antes no vale: las vistas por las que se resuelven los permisos lo dejan fuera.
-- jighub:compatible: mismas columnas; solo deja de dar las filas de cuentas vetadas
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
                  WHEN r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp() THEN r.fallback2_role END, '')::text AS next_role
FROM project_roles r
WHERE (r.expires_at IS NULL OR r.expires_at > statement_timestamp()
    OR r.fallback_role IS NOT NULL AND (r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp())
    OR r.fallback2_role IS NOT NULL AND (r.fallback2_expires_at IS NULL OR r.fallback2_expires_at > statement_timestamp()))
  AND NOT EXISTS (SELECT 1 FROM org_blocks b WHERE b.org_id = r.org_id
    AND (b.user_id = r.user_id OR b.user_id = (SELECT u.responsible_user_id FROM users u WHERE u.id = r.user_id)));

-- jighub:compatible: mismas columnas; solo deja de dar las filas de cuentas vetadas
CREATE OR REPLACE VIEW team_reach WITH (security_invoker = true) AS
SELECT l.ancestor_id AS team_id, m.org_id, m.user_id, m.team_id AS member_of,
       GREATEST(m.created_at, l.linked_at)::timestamptz AS created_at
FROM team_members m JOIN team_lineage l ON l.team_id = m.team_id
WHERE NOT EXISTS (SELECT 1 FROM org_blocks b WHERE b.org_id = m.org_id
    AND (b.user_id = m.user_id OR b.user_id = (SELECT u.responsible_user_id FROM users u WHERE u.id = m.user_id)));

-- +goose Down
CREATE OR REPLACE VIEW team_reach WITH (security_invoker = true) AS
SELECT l.ancestor_id AS team_id, m.org_id, m.user_id, m.team_id AS member_of,
       GREATEST(m.created_at, l.linked_at)::timestamptz AS created_at
FROM team_members m JOIN team_lineage l ON l.team_id = m.team_id;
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
                  WHEN r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp() THEN r.fallback2_role END, '')::text AS next_role
FROM project_roles r
WHERE r.expires_at IS NULL OR r.expires_at > statement_timestamp()
    OR r.fallback_role IS NOT NULL AND (r.fallback_expires_at IS NULL OR r.fallback_expires_at > statement_timestamp())
    OR r.fallback2_role IS NOT NULL AND (r.fallback2_expires_at IS NULL OR r.fallback2_expires_at > statement_timestamp());
DROP TRIGGER jighub_vetada ON org_members;
DROP TRIGGER jighub_vetada ON team_members;
DROP TRIGGER jighub_vetada ON project_roles;
DROP FUNCTION jighub_no_vetada();
DROP FUNCTION jighub_vetada(uuid, uuid);
