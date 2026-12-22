-- +goose Up
-- Bajar de rol revoca lo que solo valía por el rol anterior, para que devolverlo no lo resucite (docs/CUENTAS-Y-PERMISOS.md,
-- «Salir, ser expulsada o desactivada»). Es un disparador porque el rol cambia por varios caminos (miembros, invitación, SCIM,
-- SSO) y ninguno puede saltárselo.
-- +goose StatementBegin
CREATE FUNCTION jighub_bajar_de_rol() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF (SELECT is_instance_admin FROM users WHERE id = NEW.user_id) THEN
        RETURN NEW; -- la administración de la instalación sigue pudiendo
    END IF;
    -- Deja de administrar agentes de la organización.
    IF OLD.role IN ('owner', 'maintainer') AND NEW.role NOT IN ('owner', 'maintainer') THEN
        UPDATE api_tokens SET revoked_at = now() WHERE revoked_at IS NULL AND created_by = NEW.user_id
            AND user_id IN (SELECT id FROM users WHERE responsible_org_id = NEW.org_id);
        UPDATE oauth_grants SET revoked_at = now(), revoked_reason = 'quien la aprobó bajó de rol' WHERE revoked_at IS NULL
            AND approved_by = NEW.user_id AND user_id IN (SELECT id FROM users WHERE responsible_org_id = NEW.org_id);
        UPDATE trust_policies SET expires_at = now(), updated_at = now()
            WHERE org_id = NEW.org_id AND created_by = NEW.user_id AND expires_at > now();
    END IF;
    -- Deja de ser dueña.
    IF OLD.role = 'owner' AND NEW.role <> 'owner' THEN
        UPDATE org_invitations SET revoked_at = now()
            WHERE org_id = NEW.org_id AND created_by = NEW.user_id AND used_at IS NULL AND revoked_at IS NULL;
        UPDATE scim_tokens SET revoked_at = now() WHERE org_id = NEW.org_id AND created_by = NEW.user_id AND revoked_at IS NULL;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER org_members_bajar_de_rol AFTER UPDATE OF role ON org_members
    FOR EACH ROW EXECUTE FUNCTION jighub_bajar_de_rol();

-- +goose Down
DROP TRIGGER org_members_bajar_de_rol ON org_members;
DROP FUNCTION jighub_bajar_de_rol();
