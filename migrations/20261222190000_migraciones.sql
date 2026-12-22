-- +goose Up
-- Migración completa de un repositorio de otro sistema (hoy GitHub; GitLab con la misma interfaz): docs/MIGRACION.md.
-- Una migración reúne piezas (código, etiquetas, hitos, issues, versiones, pull requests) que corren en orden como un trabajo
-- de la cola. El código y los issues los hacen internal/onboarding e internal/ghimport; esta tabla solo lleva la cuenta.

CREATE TABLE migrations (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id           uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    project_id       uuid REFERENCES projects (id) ON DELETE SET NULL,
    requested_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    provider         text NOT NULL CHECK (provider ~ '^[a-z]{2,16}$'),
    -- Clave del origen, por ejemplo github.com/dueño/repo (la misma que usan issue_imports y pull_imports).
    source           text NOT NULL CHECK (char_length(source) BETWEEN 3 AND 200),
    repo             text NOT NULL,
    pieces           text[] NOT NULL,
    include_closed   boolean NOT NULL DEFAULT true,
    -- Destino: un proyecto nuevo (el código entra con su historia) o uno que ya existe en jighub (sin pieza de código).
    target           text NOT NULL CHECK (target IN ('new', 'existing')),
    slug             text NOT NULL,
    name             text NOT NULL,
    description      text NOT NULL DEFAULT '',
    visibility       text NOT NULL CHECK (visibility IN ('private', 'internal', 'public')),
    branch           text NOT NULL DEFAULT '',
    -- La importación del código (project_imports) que esta migración encargó; su página sigue siendo /importaciones/{id}.
    import_id        uuid REFERENCES project_imports (id) ON DELETE SET NULL,
    state            text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued', 'running', 'waiting', 'done', 'failed', 'canceled')),
    detail           text NOT NULL DEFAULT '',
    error_code       text NOT NULL DEFAULT '',
    error            text NOT NULL DEFAULT '',
    attempts         integer NOT NULL DEFAULT 0,
    cancel_requested boolean NOT NULL DEFAULT false,
    -- Hasta cuándo espera por el límite de peticiones del origen.
    wait_until       timestamptz,
    requests         integer NOT NULL DEFAULT 0,
    -- Token del origen, cifrado (AES-GCM con la clave maestra) y solo mientras la migración vive: se borra al terminar, fallar,
    -- cancelar o a las 24 horas.
    token_sealed     bytea,
    token_expires_at timestamptz,
    log              jsonb NOT NULL DEFAULT '[]',
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now(),
    finished_at      timestamptz
);
CREATE INDEX migrations_org_idx ON migrations (org_id, created_at DESC);
CREATE INDEX migrations_user_idx ON migrations (requested_by, created_at DESC);
CREATE INDEX migrations_token_idx ON migrations (token_expires_at) WHERE token_sealed IS NOT NULL;
-- Una migración viva por proyecto de destino y origen: repetir el formulario no lanza dos a la vez.
CREATE UNIQUE INDEX migrations_live_key ON migrations (org_id, slug, source) WHERE state IN ('queued', 'running', 'waiting');

-- Cada pieza de una migración con su avance. `total` es 0 cuando el origen no lo dice.
CREATE TABLE migration_steps (
    migration_id uuid NOT NULL REFERENCES migrations (id) ON DELETE CASCADE,
    piece        text NOT NULL,
    position     integer NOT NULL,
    state        text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'running', 'waiting', 'done', 'failed', 'skipped')),
    total        integer NOT NULL DEFAULT 0,
    created      integer NOT NULL DEFAULT 0,
    existing     integer NOT NULL DEFAULT 0,
    unlinked     integer NOT NULL DEFAULT 0,
    failed       integer NOT NULL DEFAULT 0,
    detail       text NOT NULL DEFAULT '',
    error        text NOT NULL DEFAULT '',
    started_at   timestamptz,
    finished_at  timestamptz,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (migration_id, piece)
);

-- Lo que quedó sin enlazar o sin traer, y por qué (una versión cuyo tag no está en el tronco, un nombre que jig no admite…).
-- `body` guarda el texto de origen para no perderlo.
CREATE TABLE migration_notes (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    migration_id uuid NOT NULL REFERENCES migrations (id) ON DELETE CASCADE,
    piece        text NOT NULL,
    ref          text NOT NULL,
    message      text NOT NULL,
    body         text NOT NULL DEFAULT '',
    url          text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (migration_id, piece, ref)
);

-- Un pull request unido de origen (`github.com/dueño/repo` + su número) y el @N donde su descripción y su conversación cuelgan.
-- Reimportar no duplica: si no cambió en el origen se salta, y cada comentario se reconoce por su id de origen.
CREATE TABLE pull_imports (
    project_id        uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    source            text NOT NULL,
    source_number     integer NOT NULL CHECK (source_number > 0),
    tx                bigint NOT NULL,
    title             text NOT NULL,
    source_updated_at timestamptz NOT NULL,
    imported_at       timestamptz NOT NULL DEFAULT now(),
    imported_by       text NOT NULL,
    PRIMARY KEY (project_id, source, source_number)
);
CREATE INDEX pull_imports_tx_idx ON pull_imports (project_id, tx);

CREATE TABLE pull_import_comments (
    project_id        uuid NOT NULL,
    source            text NOT NULL,
    source_number     integer NOT NULL,
    -- issue (comentario de la conversación), review (reseña con texto) o line (comentario sobre una línea del diff).
    kind              text NOT NULL CHECK (kind IN ('issue', 'review', 'line')),
    source_comment_id bigint NOT NULL,
    comment_id        uuid NOT NULL REFERENCES conv_comments (id) ON DELETE CASCADE,
    PRIMARY KEY (project_id, source, kind, source_comment_id),
    CONSTRAINT pull_import_comments_pull_fk FOREIGN KEY (project_id, source, source_number) REFERENCES pull_imports (project_id, source, source_number) ON DELETE CASCADE
);
CREATE INDEX pull_import_comments_pull_idx ON pull_import_comments (project_id, source, source_number);

-- +goose Down
DROP TABLE pull_import_comments;
DROP TABLE pull_imports;
DROP TABLE migration_notes;
DROP TABLE migration_steps;
DROP TABLE migrations;
