-- +goose Up
-- Cuánto guarda un proyecto las ejecuciones de sus tareas (con su registro) y los archivos que dejan. Sin fila: 90 y 14 días.
-- jighub:compatible: tabla nueva; la versión anterior no la lee.
CREATE TABLE task_retention (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    run_days   int NOT NULL CHECK (run_days BETWEEN 1 AND 365),
    file_days  int NOT NULL CHECK (file_days BETWEEN 1 AND 90 AND file_days <= run_days),
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('task_retention', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('task_retention');
DROP TABLE task_retention;
