-- +goose Up
-- Imagen pública con el total de tokens de un proyecto, para su README (docs/API.md «Gasto de tokens»). Sin fila, apagada.
-- jighub:compatible: una tabla nueva vacía.
CREATE TABLE project_usage_badge (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    days       integer NOT NULL CHECK (days IN (7, 30, 90, 365)),
    enabled_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('project_usage_badge', 'project_id', 'projects', 'estricta');

-- +goose Down
DROP TABLE project_usage_badge;
