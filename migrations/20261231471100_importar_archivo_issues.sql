-- +goose Up
-- Importar el archivo de issues de otra instalación (internal/issueload).

-- Cuándo llegó aquí un issue importado. Conserva su fecha de creación de origen, que puede ser anterior a cambios del tronco
-- que dicen `fixes #N`: para esos cambios el issue no existía (IssueExistedAt).
ALTER TABLE issues ADD COLUMN imported_at timestamptz;

-- Un archivo subido: primero se comprueba entero (checked), quien lo subió confirma y entra entero o nada (done). El archivo vive
-- en JIGHUB_DATA_DIR/importaciones-issues/<id>.zip hasta entonces.
CREATE TABLE issue_file_imports (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    requested_by uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    state        text NOT NULL DEFAULT 'uploaded' CHECK (state IN ('uploaded', 'checked', 'confirmed', 'done', 'failed', 'expired')),
    error        text NOT NULL DEFAULT '',
    bytes        bigint NOT NULL DEFAULT 0,
    -- Lo que dice el archivo de sí mismo, ya limpio.
    source       text NOT NULL DEFAULT '',
    exported_by  text NOT NULL DEFAULT '',
    exported_at  timestamptz,
    issues       integer NOT NULL DEFAULT 0,
    comments     integer NOT NULL DEFAULT 0,
    neutralised  integer NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL DEFAULT now(),
    finished_at  timestamptz,
    expires_at   timestamptz NOT NULL
);
CREATE UNIQUE INDEX issue_file_imports_live_key ON issue_file_imports (project_id) WHERE state IN ('uploaded', 'checked', 'confirmed');
CREATE INDEX issue_file_imports_project_idx ON issue_file_imports (project_id, created_at DESC);
SELECT jighub_rls_aplicar('issue_file_imports', 'project_id', 'projects', 'estricta');

-- A qué cuenta de aquí corresponde un nombre del origen. Lo propone quien mantiene el proyecto y solo vale cuando esa cuenta lo
-- confirma. No cambia la autoría de nada: es lo que se enseña al lado de «importado:nombre».
CREATE TABLE issue_import_people (
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    name         text NOT NULL,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    proposed_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    proposed_at  timestamptz NOT NULL DEFAULT now(),
    confirmed_at timestamptz,
    PRIMARY KEY (project_id, name, user_id)
);
CREATE UNIQUE INDEX issue_import_people_confirmed_key ON issue_import_people (project_id, name) WHERE confirmed_at IS NOT NULL;
SELECT jighub_rls_aplicar('issue_import_people', 'project_id', 'projects', 'estricta');

-- +goose Down
DROP TABLE issue_import_people;
DROP TABLE issue_file_imports;
ALTER TABLE issues DROP COLUMN imported_at;
