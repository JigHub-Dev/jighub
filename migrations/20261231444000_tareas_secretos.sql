-- +goose Up
-- Tareas en runners (docs/diseno/TAREAS-EN-RUNNERS.md): secretos de un proyecto, qué definición de cada tarea aceptó quien
-- administra y qué máquinas pueden recibir secretos. Todo se va con el proyecto.
-- jighub:compatible: tablas nuevas; el binario anterior no las lee ni las escribe.

-- sealed es el valor cifrado con la clave maestra (internal/secretbox), atado a `task-secret:<proyecto>:<nombre>`.
CREATE TABLE task_secrets (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    name       text NOT NULL CHECK (name ~ '^[A-Z][A-Z0-9_]{0,127}$'),
    sealed     bytea NOT NULL,
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, name)
);

-- fingerprint es la huella de la definición aceptada: si la tarea cambia, ya no coincide y se vuelve a pedir.
CREATE TABLE task_accepts (
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    task        text NOT NULL,
    fingerprint text NOT NULL,
    accepted_tx bigint NOT NULL,
    accepted_by uuid REFERENCES users (id) ON DELETE SET NULL,
    accepted_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, task)
);

-- Quitar la máquina del proyecto quita también su autorización: al volver a asignarla hay que darla otra vez.
CREATE TABLE task_secret_runners (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    runner_id  uuid NOT NULL,
    added_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    added_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, runner_id),
    FOREIGN KEY (runner_id, project_id) REFERENCES runner_projects (runner_id, project_id) ON DELETE CASCADE
);

SELECT jighub_rls_aplicar('task_secrets', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('task_accepts', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('task_secret_runners', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('task_secret_runners');
SELECT jighub_rls_quitar('task_accepts');
SELECT jighub_rls_quitar('task_secrets');
DROP TABLE task_secret_runners;
DROP TABLE task_accepts;
DROP TABLE task_secrets;
