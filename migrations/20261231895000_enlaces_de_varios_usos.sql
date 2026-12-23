-- Enlaces de invitación de varios usos: cuántos admiten, cuántos llevan y quién entró con cada uno. Y los permisos
-- org.invites y project.invites en los clientes propios.

-- +goose Up
ALTER TABLE org_invitations
    ADD COLUMN max_uses integer NOT NULL DEFAULT 1 CHECK (max_uses BETWEEN 1 AND 100),
    ADD COLUMN uses integer NOT NULL DEFAULT 0;
-- jighub:compatible: columnas nuevas con valor por defecto; la versión anterior no las escribe y trata todo enlace como de un uso
UPDATE org_invitations SET uses = 1 WHERE used_at IS NOT NULL;

CREATE TABLE org_invitation_uses (
    invitation_id uuid NOT NULL REFERENCES org_invitations (id) ON DELETE CASCADE,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    org_id        uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    used_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (invitation_id, user_id)
);
INSERT INTO org_invitation_uses (invitation_id, user_id, org_id, used_at)
SELECT id, used_by, org_id, used_at FROM org_invitations WHERE used_by IS NOT NULL AND used_at IS NOT NULL;
SELECT jighub_rls_aplicar('org_invitation_uses', NULL, NULL, 'estricta');

UPDATE oauth_apps SET scopes = scopes || ARRAY(
    SELECT s FROM unnest(ARRAY['org.invites', 'project.invites']) s WHERE NOT s = ANY(scopes))
WHERE client_id = 'jighub-terminal';

-- +goose Down
UPDATE oauth_apps SET scopes = ARRAY(SELECT s FROM unnest(scopes) s WHERE s NOT IN ('org.invites', 'project.invites'))
WHERE client_id = 'jighub-terminal';
DROP TABLE org_invitation_uses;
ALTER TABLE org_invitations DROP COLUMN uses, DROP COLUMN max_uses;
