-- +goose Up
-- Permisos máximos de los agentes en una organización (docs/diseno/tokens-con-sso.md, «Tope de los agentes»).
-- jighub:compatible: tabla nueva; el binario anterior no la lee (y no aplica el tope).
CREATE TABLE org_agent_ceiling (
    org_id     uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    max_role   text NOT NULL CHECK (max_role IN ('reader', 'contributor', 'maintainer')),
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('org_agent_ceiling', NULL, NULL, 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('org_agent_ceiling');
DROP TABLE org_agent_ceiling;
