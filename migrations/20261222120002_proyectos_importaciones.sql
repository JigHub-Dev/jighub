-- +goose Up
-- Crear, importar, archivar y borrar proyectos (docs/PROYECTOS.md).

-- Un proyecto archivado es de solo lectura en jighub. jig no sabe de archivado: es una marca de jighub.
ALTER TABLE projects
    ADD COLUMN archived_at timestamptz,
    ADD COLUMN archived_by uuid REFERENCES users (id) ON DELETE SET NULL;

-- Un proyecto borrado en jighub sigue existiendo en jigd (jig no tiene operación de borrar, ver docs/PETICIONES-A-JIG.md).
-- La lápida impide que la sincronización de proyectos de jigd (JIGHUB_SYNC_ALL_PROJECTS) lo registre otra vez.
CREATE TABLE project_tombstones (
    jigd_project text PRIMARY KEY,
    org_id       uuid REFERENCES organizations (id) ON DELETE SET NULL,
    slug         text NOT NULL,
    deleted_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    deleted_at   timestamptz NOT NULL DEFAULT now()
);

-- Una importación desde git es un trabajo de la cola con su historia: dónde va, qué dijo git y por qué falló. El token
-- de un repositorio privado vive aquí cifrado (AES-GCM con la clave maestra) solo mientras hace falta: se borra al terminar,
-- fallar sin remedio, cancelar o vencer.
CREATE TABLE project_imports (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id           uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    project_id       uuid REFERENCES projects (id) ON DELETE SET NULL,
    requested_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    source_url       text NOT NULL,
    branch           text NOT NULL DEFAULT '',
    history          boolean NOT NULL DEFAULT true,
    slug             text NOT NULL,
    name             text NOT NULL,
    description      text NOT NULL DEFAULT '',
    visibility       text NOT NULL CHECK (visibility IN ('private', 'internal', 'public')),
    jigd_project     text NOT NULL,
    state            text NOT NULL DEFAULT 'queued'
                     CHECK (state IN ('queued', 'cloning', 'importing', 'registering', 'done', 'failed', 'canceled')),
    detail           text NOT NULL DEFAULT '',
    progress         integer NOT NULL DEFAULT 0 CHECK (progress BETWEEN 0 AND 100),
    commits_total    integer,
    commits_imported integer,
    default_branch   text NOT NULL DEFAULT '',
    detected_lang    text NOT NULL DEFAULT '',
    error_code       text NOT NULL DEFAULT '',
    error            text NOT NULL DEFAULT '',
    attempts         integer NOT NULL DEFAULT 0,
    cancel_requested boolean NOT NULL DEFAULT false,
    jigd_done_at     timestamptz,
    token_sealed     bytea,
    token_expires_at timestamptz,
    log              jsonb NOT NULL DEFAULT '[]',
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    finished_at      timestamptz
);
CREATE INDEX project_imports_org_idx ON project_imports (org_id, created_at DESC);
-- El nombre corto y el nombre en jigd quedan reservados mientras una importación sigue en marcha.
CREATE UNIQUE INDEX project_imports_slug_active ON project_imports (org_id, slug)
    WHERE state IN ('queued', 'cloning', 'importing', 'registering');
CREATE UNIQUE INDEX project_imports_jigd_active ON project_imports (jigd_project)
    WHERE state IN ('queued', 'cloning', 'importing', 'registering');
CREATE INDEX project_imports_token_idx ON project_imports (token_expires_at) WHERE token_sealed IS NOT NULL;

-- Autores que trajo la historia de git, por correo. A qué cuenta corresponden no se guarda: se calcula al leer con los
-- correos verificados de cada cuenta (identities), así que quien verifica su correo después también queda reconocido.
CREATE TABLE project_import_authors (
    import_id uuid NOT NULL REFERENCES project_imports (id) ON DELETE CASCADE,
    email     text NOT NULL,
    name      text NOT NULL,
    commits   integer NOT NULL,
    first_at  timestamptz,
    last_at   timestamptz,
    PRIMARY KEY (import_id, email)
);

-- +goose Down
DROP TABLE project_import_authors;
DROP TABLE project_imports;
DROP TABLE project_tombstones;
ALTER TABLE projects DROP COLUMN archived_by, DROP COLUMN archived_at;
