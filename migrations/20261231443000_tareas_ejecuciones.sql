-- +goose Up
-- Ejecuciones de tareas en runners (internal/tasks/runs.go, docs/diseno/TAREAS-EN-RUNNERS.md). Nada de esto corre en el servidor:
-- jigd encola y una máquina del proyecto ejecuta; aquí queda el estado, el registro tapado y los archivos.
CREATE TABLE task_runs (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id       uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    task             text NOT NULL,
    tx               bigint NOT NULL,
    fingerprint      text NOT NULL DEFAULT '', -- la huella de la definición de ese @N
    params           jsonb NOT NULL DEFAULT '{}',
    secret_names     text[] NOT NULL DEFAULT '{}',
    trigger_kind     text NOT NULL CHECK (trigger_kind IN ('manual', 'repeat', 'land', 'green', 'release', 'schedule')),
    actor_id         uuid REFERENCES users (id) ON DELETE SET NULL,
    actor_name       text NOT NULL DEFAULT '',
    state            text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'ok', 'failed', 'canceled', 'expired', 'lost')),
    job_id           text NOT NULL DEFAULT '', -- vacío: todavía no está en la cola de jigd
    dispatched_at    timestamptz,
    runner_id        uuid REFERENCES runners (id) ON DELETE SET NULL,
    runner_name      text NOT NULL DEFAULT '',
    secrets_at       timestamptz, -- los secretos se entregan una sola vez
    cancel_at        timestamptz,
    exit_code        int,
    timed_out        boolean NOT NULL DEFAULT false,
    duration_ms      bigint,
    output           text NOT NULL DEFAULT '',
    detail           text NOT NULL DEFAULT '', -- por qué acabó así, para la pantalla
    log_bytes        bigint NOT NULL DEFAULT 0,
    log_chunks       int NOT NULL DEFAULT 0,
    log_trimmed      boolean NOT NULL DEFAULT false,
    -- Lo entregado a la máquina, cifrado, para seguir tapándolo aunque el secreto cambie o se borre. Se vacía al terminar.
    delivered        bytea,
    checked_at       timestamptz, -- última vez que se preguntó a jigd
    created_at       timestamptz NOT NULL DEFAULT now(),
    started_at       timestamptz,
    finished_at      timestamptz
);
CREATE INDEX task_runs_project_idx ON task_runs (project_id, created_at DESC);
CREATE INDEX task_runs_task_idx ON task_runs (project_id, task, created_at DESC);
CREATE INDEX task_runs_active_idx ON task_runs (checked_at) WHERE state IN ('queued', 'running');
CREATE INDEX task_runs_age_idx ON task_runs (created_at);

-- El registro, a trozos de líneas enteras ya tapadas. Se guardan el principio y el final.
CREATE TABLE task_run_log (
    run_id uuid NOT NULL REFERENCES task_runs (id) ON DELETE CASCADE,
    pos    bigint NOT NULL,
    data   bytea NOT NULL,
    PRIMARY KEY (run_id, pos)
);

-- Los archivos guardados. En disco van en DataDir/runs/<proyecto>/<ejecución>/<id>: la ruta que dio la máquina nunca es una
-- ruta del servidor.
CREATE TABLE task_run_files (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    run_id     uuid NOT NULL REFERENCES task_runs (id) ON DELETE CASCADE,
    path       text NOT NULL,
    size       bigint NOT NULL,
    sha256     text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (run_id, path)
);
CREATE INDEX task_run_files_age_idx ON task_run_files (created_at);

-- Hasta dónde llegó lo automático de cada tarea. Aparte de las ejecuciones: borrarlas (a mano o a los 90 días) no vuelve a
-- lanzar nada. kind: 'auto' (land y green), 'schedule' o 'release:<@N>'.
CREATE TABLE task_marks (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    task       text NOT NULL,
    kind       text NOT NULL,
    tx         bigint NOT NULL,
    at         timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, task, kind)
);

SELECT jighub_rls_aplicar('task_marks', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('task_runs', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('task_run_log', 'run_id', 'task_runs', 'estricta');
SELECT jighub_rls_aplicar('task_run_files', 'run_id', 'task_runs', 'estricta');

-- +goose Down
DROP TABLE task_run_files;
DROP TABLE task_run_log;
DROP TABLE task_runs;
DROP TABLE task_marks;
DROP FUNCTION IF EXISTS jighub_org_de_task_marks();
DROP FUNCTION IF EXISTS jighub_org_de_task_run_files();
DROP FUNCTION IF EXISTS jighub_org_de_task_run_log();
DROP FUNCTION IF EXISTS jighub_org_de_task_runs();
