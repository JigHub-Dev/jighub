-- +goose Up
-- Los enlaces de invitación que dejan de valer quedan anulados, para que no revivan (docs/diseno/enlace-de-invitacion.md). En
-- la base porque el acceso cambia por varios caminos (ajustes, salir, SCIM, equipos, caducidad) y ninguno puede saltárselo. Al
-- dejar de ser dueño de la organización ya los anula jighub_bajar_de_rol.

-- Los enlaces de proyecto de la organización cuyo autor ya no puede darlos: ni administra la instalación, ni es dueño de la
-- organización, ni dueño del proyecto (suyo o por un equipo).
-- +goose StatementBegin
CREATE FUNCTION jighub_enlaces_sin_autor(organizacion uuid) RETURNS void LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    UPDATE org_invitations i SET revoked_at = now()
     WHERE i.org_id = organizacion AND i.project_id IS NOT NULL AND i.created_by IS NOT NULL AND i.used_at IS NULL AND i.revoked_at IS NULL
       AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = i.created_by AND u.is_instance_admin)
       AND NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = i.org_id AND m.user_id = i.created_by AND m.role = 'owner')
       AND NOT EXISTS (SELECT 1 FROM project_roles_live r WHERE r.project_id = i.project_id AND r.user_id = i.created_by AND r.role = 'owner')
       AND NOT EXISTS (SELECT 1 FROM project_roles_live r JOIN team_reach t ON t.team_id = r.team_id
                        WHERE r.project_id = i.project_id AND t.user_id = i.created_by AND r.role = 'owner');
END
$$;
-- +goose StatementEnd

-- Quitar o cambiar un acceso de proyecto anula el enlace de ese proyecto que la cuenta tenía tomado; si era de dueño, además los
-- que ya no puede dar quien los creó.
-- +goose StatementBegin
CREATE FUNCTION jighub_enlaces_de_acceso() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF OLD.role = NEW.role THEN
            RETURN NULL;
        END IF;
    END IF;
    IF OLD.user_id IS NOT NULL THEN
        UPDATE org_invitations SET revoked_at = now()
         WHERE project_id = OLD.project_id AND claimed_by = OLD.user_id AND used_at IS NULL AND revoked_at IS NULL;
    END IF;
    IF OLD.role = 'owner' THEN
        PERFORM jighub_enlaces_sin_autor(OLD.org_id);
    END IF;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
-- jighub:compatible: solo anula enlaces que ya no tenían que valer
CREATE TRIGGER enlaces_de_acceso AFTER UPDATE OF role OR DELETE ON project_roles FOR EACH ROW EXECUTE FUNCTION jighub_enlaces_de_acceso();

-- Salir de un equipo, o colgarlo de otro, puede quitar la propiedad de un proyecto.
-- +goose StatementBegin
CREATE FUNCTION jighub_enlaces_de_equipo() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    PERFORM jighub_enlaces_sin_autor(OLD.org_id);
    RETURN NULL;
END
$$;
-- +goose StatementEnd
-- jighub:compatible: igual que el anterior
CREATE TRIGGER enlaces_de_equipo AFTER DELETE ON team_members FOR EACH ROW EXECUTE FUNCTION jighub_enlaces_de_equipo();
-- jighub:compatible: igual que el anterior
CREATE TRIGGER enlaces_de_equipo_padre AFTER UPDATE OF parent_team_id ON teams FOR EACH ROW
    WHEN (OLD.parent_team_id IS DISTINCT FROM NEW.parent_team_id) EXECUTE FUNCTION jighub_enlaces_de_equipo();

-- Un proyecto archivado no admite gente nueva: sus enlaces pendientes se anulan y reabrirlo no los devuelve.
-- +goose StatementBegin
CREATE FUNCTION jighub_enlaces_de_archivado() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    UPDATE org_invitations SET revoked_at = now() WHERE project_id = NEW.id AND used_at IS NULL AND revoked_at IS NULL;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
-- jighub:compatible: solo anula enlaces que ya no tenían que valer
CREATE TRIGGER enlaces_de_archivado AFTER UPDATE OF archived_at ON projects FOR EACH ROW
    WHEN (OLD.archived_at IS NULL AND NEW.archived_at IS NOT NULL) EXECUTE FUNCTION jighub_enlaces_de_archivado();

-- +goose Down
DROP TRIGGER enlaces_de_archivado ON projects;
DROP FUNCTION jighub_enlaces_de_archivado();
DROP TRIGGER enlaces_de_equipo_padre ON teams;
DROP TRIGGER enlaces_de_equipo ON team_members;
DROP FUNCTION jighub_enlaces_de_equipo();
DROP TRIGGER enlaces_de_acceso ON project_roles;
DROP FUNCTION jighub_enlaces_de_acceso();
DROP FUNCTION jighub_enlaces_sin_autor(uuid);
