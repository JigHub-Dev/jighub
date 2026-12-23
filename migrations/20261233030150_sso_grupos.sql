-- +goose Up
-- Qué recibe quien entra por SSO según los grupos que manda su proveedor: un rol de organización (nunca owner) y/o un
-- equipo de la misma organización. Se aplica al sumarse; a quien ya es miembro no se le toca.
ALTER TABLE sso_connections ADD COLUMN groups_attr text NOT NULL DEFAULT '';

CREATE TABLE sso_group_rules (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    connection_id uuid NOT NULL REFERENCES sso_connections (id) ON DELETE CASCADE,
    group_value   text NOT NULL CHECK (length(group_value) BETWEEN 1 AND 256),
    role          text CHECK (role IN ('reader', 'contributor', 'maintainer')),
    team_id       uuid,
    created_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (team_id, org_id) REFERENCES teams (id, org_id) ON DELETE CASCADE,
    CONSTRAINT sso_group_rules_gives CHECK (role IS NOT NULL OR team_id IS NOT NULL)
);
CREATE UNIQUE INDEX sso_group_rules_key ON sso_group_rules (connection_id, group_value, coalesce(team_id, '00000000-0000-0000-0000-000000000000'::uuid));
CREATE INDEX sso_group_rules_org_idx ON sso_group_rules (org_id);

SELECT jighub_rls_aplicar('sso_group_rules', NULL, NULL, 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('sso_group_rules');
DROP TABLE sso_group_rules;
ALTER TABLE sso_connections DROP COLUMN groups_attr;
