-- +goose Up
-- Quien el proveedor puso en un grupo estando invitado y sin entrar todavía. Al entrar en la organización pasa al equipo: el
-- proveedor no repite un alta de grupo que ya dio por hecha.
CREATE TABLE scim_team_pending (
    org_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    team_id uuid NOT NULL,
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    PRIMARY KEY (team_id, user_id),
    FOREIGN KEY (team_id, org_id) REFERENCES teams (id, org_id) ON DELETE CASCADE
);
CREATE INDEX scim_team_pending_user_idx ON scim_team_pending (user_id, org_id);

SELECT jighub_rls_aplicar('scim_team_pending', NULL, NULL, 'estricta');

-- De una invitación hace falta saber además si la dejó una entrada por SSO (vence pronto y no cuenta como petición del
-- directorio) y si alguien la retiró a mano (entrar por SSO no la repite).
ALTER TABLE org_member_invites ADD COLUMN by_sso boolean NOT NULL DEFAULT false;
ALTER TABLE org_member_invites ADD COLUMN withdrawn boolean NOT NULL DEFAULT false;

-- Entrar (por el camino que sea) da los equipos pendientes si la organización sigue teniendo un token SCIM vivo, y los olvida
-- si ya no; salir los olvida.
-- +goose StatementBegin
CREATE FUNCTION jighub_equipos_pendientes() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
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
-- jighub:compatible: la versión anterior no escribe en scim_team_pending, así que el disparador no le cambia nada
CREATE TRIGGER equipos_pendientes AFTER INSERT OR DELETE ON org_members FOR EACH ROW EXECUTE FUNCTION jighub_equipos_pendientes();

-- +goose Down
DROP TRIGGER equipos_pendientes ON org_members;
DROP FUNCTION jighub_equipos_pendientes();
DROP TABLE scim_team_pending;
ALTER TABLE org_member_invites DROP COLUMN withdrawn;
ALTER TABLE org_member_invites DROP COLUMN by_sso;
