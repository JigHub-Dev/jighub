-- +goose Up
-- En un equipo que llena el directorio manda el directorio: se apunta a quién puso él, para que la web y la API no lo quiten
-- (internal/accounts/directorio.go). Lo marca el alta por SCIM, también la que quedaba pendiente de que la persona entrara.
ALTER TABLE team_members ADD COLUMN from_directory boolean NOT NULL DEFAULT false;

-- jighub:compatible: la misma función; solo apunta además que el alta es del directorio, en una columna que la versión anterior no lee
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_equipos_pendientes() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        INSERT INTO team_members (team_id, org_id, user_id, from_directory)
        SELECT p.team_id, p.org_id, p.user_id, true FROM scim_team_pending p WHERE p.org_id = NEW.org_id AND p.user_id = NEW.user_id
           AND EXISTS (SELECT 1 FROM scim_tokens t WHERE t.org_id = p.org_id AND t.revoked_at IS NULL AND t.expires_at > now())
        ON CONFLICT DO NOTHING;
        DELETE FROM scim_team_pending WHERE org_id = NEW.org_id AND user_id = NEW.user_id;
    ELSE
        DELETE FROM scim_team_pending WHERE org_id = OLD.org_id AND user_id = OLD.user_id;
    END IF;
    RETURN NULL;
END
$$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_equipos_pendientes() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        INSERT INTO team_members (team_id, org_id, user_id)
        SELECT p.team_id, p.org_id, p.user_id FROM scim_team_pending p WHERE p.org_id = NEW.org_id AND p.user_id = NEW.user_id
           AND EXISTS (SELECT 1 FROM scim_tokens t WHERE t.org_id = p.org_id AND t.revoked_at IS NULL AND t.expires_at > now())
        ON CONFLICT DO NOTHING;
        DELETE FROM scim_team_pending WHERE org_id = NEW.org_id AND user_id = NEW.user_id;
    ELSE
        DELETE FROM scim_team_pending WHERE org_id = OLD.org_id AND user_id = OLD.user_id;
    END IF;
    RETURN NULL;
END
$$;
-- +goose StatementEnd
ALTER TABLE team_members DROP COLUMN from_directory;
