-- +goose Up
-- jighub:compatible: una columna que puede quedar vacía y una tabla nueva; la versión anterior no las lee ni las escribe.
-- Estimación de un issue, en puntos (docs/TABLEROS.md). Las tallas son nombres de esos puntos. Cada proyecto elige si estima
-- y con qué escala: sin fila en project_estimates no se enseña ni se puede poner (lo ya puesto se conserva).
ALTER TABLE issues ADD COLUMN estimate integer CHECK (estimate BETWEEN 0 AND 999);

CREATE TABLE project_estimates (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    scale      text NOT NULL CHECK (scale IN ('points', 'sizes'))
);
SELECT jighub_rls_aplicar('project_estimates', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('project_estimates');
DROP TABLE project_estimates;
ALTER TABLE issues DROP COLUMN estimate;
