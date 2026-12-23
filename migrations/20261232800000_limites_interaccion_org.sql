-- +goose Up
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- Límite de interacción temporal de una organización (docs/COMUNIDAD-WEB.md «Límite de la organización»): como el de un proyecto, pero
-- alcanza a todos los proyectos de la organización. Lo pone quien la dirige; quien tiene un rol en el proyecto queda fuera.
SELECT set_config('jighub.bypass', 'on', true);

CREATE TABLE org_interaction_limits (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    kind       text NOT NULL CHECK (kind IN ('sin-lands', 'recien-llegados', 'miembros')),
    new_days   integer NOT NULL DEFAULT 14 CHECK (new_days BETWEEN 1 AND 365),
    reason     text NOT NULL DEFAULT '' CHECK (char_length(reason) <= 300),
    created_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    lifted_at  timestamptz,
    lifted_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT org_interaction_limits_span CHECK (expires_at > created_at)
);
CREATE INDEX org_interaction_limits_org_idx ON org_interaction_limits (org_id, created_at DESC);

SELECT jighub_rls_aplicar('org_interaction_limits', NULL, NULL, 'estricta');

-- +goose Down
SELECT set_config('jighub.bypass', 'on', true);
SELECT jighub_rls_quitar('org_interaction_limits');
DROP TABLE org_interaction_limits;
