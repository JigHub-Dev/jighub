-- +goose Up
-- jighub:compatible: columna nueva con NULL; el binario anterior no la lee ni la escribe.
-- Una sesión que NACE del SSO de una organización vale solo para ella. Es distinta de sso_connection_id, que también se pone
-- al vincular desde una sesión entera (y esa sigue entera). ON DELETE CASCADE y no SET NULL: un NULL la volvería entera.
ALTER TABLE sessions ADD COLUMN sso_only_org_id uuid REFERENCES organizations (id) ON DELETE CASCADE;

-- La única excepción: la instalación de una sola empresa. Hay una sola organización (sin contar espacios personales), la
-- conexión la puso quien administra la instalación y quien entra no la administra. La nube no la usa nunca (lo decide el
-- servidor, que aquí no se sabe en qué modo está).
-- +goose StatementBegin
CREATE FUNCTION jighub_sso_whole_account(p_connection uuid, p_org uuid, p_person uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT 1 FROM sso_connections c JOIN users a ON a.id = c.created_by
                    WHERE c.id = p_connection AND c.org_id = p_org AND a.is_instance_admin AND a.disabled_at IS NULL)
       AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = p_person AND u.is_instance_admin)
       AND NOT EXISTS (SELECT 1 FROM organizations o WHERE o.id <> p_org
                          AND NOT EXISTS (SELECT 1 FROM org_origins g WHERE g.organization_id = o.id AND g.personal))
$$;
-- +goose StatementEnd

SELECT set_config('jighub.bypass', 'on', true);

-- Las sesiones abiertas que nacieron del SSO: se marcaron en la misma transacción que las creó, así que su sso_at es su
-- created_at. Las vinculadas después desde una sesión entera tienen fechas distintas y no se tocan.
-- jighub:compatible: solo rellena la columna nueva.
UPDATE sessions s SET sso_only_org_id = c.org_id
  FROM sso_connections c
 WHERE c.id = s.sso_connection_id AND s.sso_at = s.created_at;

-- +goose Down
DROP FUNCTION jighub_sso_whole_account(uuid, uuid, uuid);
ALTER TABLE sessions DROP COLUMN sso_only_org_id;
