-- +goose Up
-- Límites de interacción temporales por proyecto (COMUNIDAD §6.8): durante un plazo de 24 horas a 6 meses, quien no es del proyecto
-- y cae en la categoría elegida no puede comentar, proponer, abrir discusiones ni destacar. Quien mantiene el proyecto, y toda
-- persona o agente con rol en él, queda fuera del límite. Un límite se quita antes de tiempo con `lifted_at`; el historial se conserva.
CREATE TABLE interaction_limits (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    kind       text NOT NULL CHECK (kind IN ('sin-lands', 'recien-llegados', 'miembros')),
    new_days   integer NOT NULL DEFAULT 14 CHECK (new_days BETWEEN 1 AND 365), -- «recién llegados»: cuenta con menos días que estos
    reason     text NOT NULL DEFAULT '',
    created_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    lifted_at  timestamptz,
    lifted_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT interaction_limits_span CHECK (expires_at > created_at)
);
CREATE INDEX interaction_limits_project_idx ON interaction_limits (project_id, created_at DESC);
CREATE INDEX interaction_limits_active_idx ON interaction_limits (project_id, expires_at) WHERE lifted_at IS NULL;

-- +goose Down
DROP TABLE interaction_limits;
