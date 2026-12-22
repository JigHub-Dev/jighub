-- +goose Up
-- En la nube, entrar en una organización ajena exige aceptar (docs/CUENTAS-Y-PERMISOS.md, «Sumar a alguien por su nombre»).
-- La invitación vive aparte de org_members y project_roles: hasta que la persona la acepta no es nada en la organización, así que
-- ninguna consulta de miembros, permisos, cupos ni avisos la ve. Las filas cerradas se guardan para los frenos contra el abuso.
CREATE TABLE org_member_invites (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id         uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    -- Nulo: invitación a la organización. Con proyecto: un rol en él para quien no es de la organización.
    project_id     uuid REFERENCES projects (id) ON DELETE CASCADE,
    user_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role           text NOT NULL CHECK (role IN ('reader', 'contributor', 'maintainer', 'owner')),
    invited_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    from_directory boolean NOT NULL DEFAULT false,
    created_at     timestamptz NOT NULL DEFAULT now(),
    expires_at     timestamptz NOT NULL,
    closed_at      timestamptz,
    outcome        text CHECK (outcome IN ('accepted', 'rejected', 'revoked')),
    CHECK ((closed_at IS NULL) = (outcome IS NULL))
);
CREATE UNIQUE INDEX org_member_invites_pendiente_idx ON org_member_invites (org_id, user_id, coalesce(project_id, '00000000-0000-0000-0000-000000000000'::uuid))
    WHERE outcome IS NULL;
CREATE INDEX org_member_invites_persona_idx ON org_member_invites (user_id) WHERE outcome IS NULL;
CREATE INDEX org_member_invites_quien_idx ON org_member_invites (invited_by) WHERE outcome IS NULL;

SELECT jighub_rls_aplicar('org_member_invites', NULL, NULL, 'estricta');

-- Cada invitación que alguien manda, para el cupo diario: aparte de org_member_invites, que se borra con su organización o su
-- proyecto. No es de ninguna organización.
CREATE TABLE member_invites_sent (
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    sent_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX member_invites_sent_idx ON member_invites_sent (user_id, sent_at);

-- La base mantiene las invitaciones al día venga de donde venga el cambio. Quien entra en la organización (por un enlace, por
-- SSO…) ya no tiene pendiente la invitación a ella, y no le serviría para volver si luego sale. Quien sale o es quitado pierde
-- las que tenía y las que él mandó, y quien deja de ser dueño, las que mandó salvo las de proyectos que sigue teniendo suyos.
-- +goose StatementBegin
CREATE FUNCTION jighub_invitaciones_al_dia() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        UPDATE org_member_invites SET outcome = 'revoked', closed_at = now()
         WHERE org_id = NEW.org_id AND user_id = NEW.user_id AND project_id IS NULL AND (outcome IS NULL OR from_directory AND outcome = 'rejected');
    ELSIF TG_OP = 'DELETE' THEN
        UPDATE org_member_invites SET outcome = 'revoked', closed_at = now()
         WHERE org_id = OLD.org_id AND outcome IS NULL AND (user_id = OLD.user_id OR (invited_by = OLD.user_id AND NOT from_directory));
    ELSIF OLD.role = 'owner' AND NEW.role <> 'owner' THEN
        UPDATE org_member_invites i SET outcome = 'revoked', closed_at = now()
         WHERE i.org_id = OLD.org_id AND i.outcome IS NULL AND i.invited_by = OLD.user_id AND NOT i.from_directory
           AND NOT EXISTS (SELECT 1 FROM project_roles r WHERE r.project_id = i.project_id AND r.user_id = OLD.user_id AND r.role = 'owner');
    END IF;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
-- jighub:compatible: la versión anterior no escribe en org_member_invites, así que el disparador no le cambia nada
CREATE TRIGGER invitaciones_al_dia AFTER INSERT OR DELETE OR UPDATE OF role ON org_members FOR EACH ROW EXECUTE FUNCTION jighub_invitaciones_al_dia();

-- Un acceso de proyecto dado, cambiado o quitado después manda sobre la invitación que hubiera pendiente.
-- +goose StatementBegin
CREATE FUNCTION jighub_invitaciones_de_proyecto() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
DECLARE
    pid uuid;
    uid uuid;
BEGIN
    IF TG_OP = 'DELETE' THEN
        pid := OLD.project_id; uid := OLD.user_id;
    ELSE
        pid := NEW.project_id; uid := NEW.user_id;
    END IF;
    IF uid IS NULL THEN
        RETURN NULL; -- el acceso de un equipo
    END IF;
    UPDATE org_member_invites SET outcome = 'revoked', closed_at = now() WHERE project_id = pid AND user_id = uid AND outcome IS NULL;
    -- Quien deja de ser dueño del proyecto pierde las que mandó en él, salvo que sea dueño de la organización.
    IF TG_OP <> 'INSERT' THEN
        IF OLD.role = 'owner' AND (TG_OP = 'DELETE' OR NEW.role <> 'owner') THEN
            UPDATE org_member_invites i SET outcome = 'revoked', closed_at = now()
             WHERE i.project_id = pid AND i.outcome IS NULL AND i.invited_by = uid AND NOT i.from_directory
               AND NOT EXISTS (SELECT 1 FROM org_members om WHERE om.org_id = i.org_id AND om.user_id = uid AND om.role = 'owner');
        END IF;
    END IF;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
-- jighub:compatible: igual que el anterior: solo toca org_member_invites
CREATE TRIGGER invitaciones_de_proyecto AFTER INSERT OR UPDATE OR DELETE ON project_roles FOR EACH ROW EXECUTE FUNCTION jighub_invitaciones_de_proyecto();

-- Una cuenta suspendida o borrada ya no invita; borrada, tampoco tiene nada que contestar.
-- +goose StatementBegin
CREATE FUNCTION jighub_invitaciones_de_cuenta() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF NEW.disabled_at IS NOT NULL AND OLD.disabled_at IS NULL OR NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL THEN
        UPDATE org_member_invites SET outcome = 'revoked', closed_at = now() WHERE invited_by = NEW.id AND outcome IS NULL AND NOT from_directory;
    END IF;
    IF NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL THEN
        UPDATE org_member_invites SET outcome = 'revoked', closed_at = now() WHERE user_id = NEW.id AND (outcome IS NULL OR outcome = 'rejected');
        DELETE FROM member_invites_sent WHERE user_id = NEW.id;
    END IF;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
-- jighub:compatible: igual que los anteriores: la versión anterior no lee ni escribe las invitaciones por nombre
CREATE TRIGGER invitaciones_de_cuenta AFTER UPDATE OF disabled_at, deleted_at ON users FOR EACH ROW EXECUTE FUNCTION jighub_invitaciones_de_cuenta();

-- +goose Down
DROP TRIGGER invitaciones_de_cuenta ON users;
DROP FUNCTION jighub_invitaciones_de_cuenta();
DROP TRIGGER invitaciones_de_proyecto ON project_roles;
DROP FUNCTION jighub_invitaciones_de_proyecto();
DROP TRIGGER invitaciones_al_dia ON org_members;
DROP FUNCTION jighub_invitaciones_al_dia();
DROP TABLE member_invites_sent;
DROP TABLE org_member_invites;
