-- Proyectos cuyo dueño prefiere que, al compartirlos, salga la tarjeta de datos y no la portada de su README.
-- +goose Up
CREATE TABLE project_card_data (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    chosen_at  timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('project_card_data', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('project_card_data');
DROP TABLE project_card_data;
