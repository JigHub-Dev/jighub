-- +goose Up
-- Quitar la administración de la instalación revoca lo que solo valía por ella en cada organización (donde sigue siendo dueña o
-- mantenedora, nada). Las políticas de CI las caduca la regla de internal/citrust.
-- +goose StatementBegin
CREATE FUNCTION jighub_dejar_administracion() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE antes text := coalesce(current_setting('jighub.bypass', true), '');
BEGIN
    PERFORM set_config('jighub.bypass', 'on', true); -- hay que ver todas sus organizaciones
    UPDATE api_tokens t SET revoked_at = now() FROM users a
        WHERE t.user_id = a.id AND t.created_by = NEW.id AND t.revoked_at IS NULL AND a.responsible_org_id IS NOT NULL
        AND NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = a.responsible_org_id AND m.user_id = NEW.id AND m.role IN ('owner', 'maintainer'));
    UPDATE oauth_grants g SET revoked_at = now(), revoked_reason = 'quien la aprobó dejó la administración' FROM users a
        WHERE g.user_id = a.id AND g.approved_by = NEW.id AND g.revoked_at IS NULL AND a.responsible_org_id IS NOT NULL
        AND NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = a.responsible_org_id AND m.user_id = NEW.id AND m.role IN ('owner', 'maintainer'));
    UPDATE org_invitations i SET revoked_at = now()
        WHERE i.created_by = NEW.id AND i.used_at IS NULL AND i.revoked_at IS NULL
        AND NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = i.org_id AND m.user_id = NEW.id AND m.role = 'owner');
    UPDATE scim_tokens s SET revoked_at = now()
        WHERE s.created_by = NEW.id AND s.revoked_at IS NULL
        AND NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = s.org_id AND m.user_id = NEW.id AND m.role = 'owner');
    PERFORM set_config('jighub.bypass', antes, true);
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER users_dejar_administracion AFTER UPDATE OF is_instance_admin ON users
    FOR EACH ROW WHEN (OLD.is_instance_admin AND NOT NEW.is_instance_admin) EXECUTE FUNCTION jighub_dejar_administracion();

-- +goose Down
DROP TRIGGER users_dejar_administracion ON users;
DROP FUNCTION jighub_dejar_administracion();
