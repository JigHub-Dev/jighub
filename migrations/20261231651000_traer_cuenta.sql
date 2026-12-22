-- +goose Up
-- Traer una cuenta u organización entera de GitHub o GitLab (docs/diseno/traer-cuenta.md). Una tanda (account_imports) es la
-- lista de repositorios de la cuenta; cada uno elegido corre como una migración normal (migrations).

CREATE TABLE account_imports (
    id               uuid PRIMARY KEY,
    org_id           uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    requested_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    provider         text NOT NULL CHECK (provider ~ '^[a-z]{2,16}$'),
    -- Servidor propio (GitLab); vacío es el servicio público.
    server           text NOT NULL DEFAULT '',
    account          text NOT NULL CHECK (char_length(account) BETWEEN 1 AND 300),
    -- draft: listada y sin empezar. running: hay un trabajo que la lleva.
    state            text NOT NULL DEFAULT 'draft' CHECK (state IN ('draft', 'running', 'done', 'canceled')),
    -- Visibilidad máxima elegida; la de cada repositorio nunca pasa además de la que tiene en el origen.
    visibility       text NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'internal', 'public')),
    pieces           text[] NOT NULL DEFAULT '{}',
    include_closed   boolean NOT NULL DEFAULT false,
    -- Se pidió con token: si vence, no se sigue sin él.
    had_token        boolean NOT NULL DEFAULT false,
    -- Token del origen, cifrado (AES-GCM con la clave maestra): se borra al terminar, cancelar o al vencer.
    token_sealed     bytea,
    token_expires_at timestamptz,
    -- El origen tenía más repositorios de los que se listan.
    truncated        boolean NOT NULL DEFAULT false,
    detail           text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now(),
    updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX account_imports_org_idx ON account_imports (org_id, created_at DESC);
CREATE INDEX account_imports_person_idx ON account_imports (requested_by, created_at DESC);
-- Una tanda en marcha por persona.
CREATE UNIQUE INDEX account_imports_running_key ON account_imports (requested_by) WHERE state = 'running';

CREATE TABLE account_import_repos (
    id           uuid PRIMARY KEY,
    batch_id     uuid NOT NULL REFERENCES account_imports (id) ON DELETE CASCADE,
    position     integer NOT NULL,
    -- Ruta en el origen: cuenta/repo o grupo/subgrupo/proyecto.
    path         text NOT NULL,
    -- Nombre corto del proyecto en jighub.
    name         text NOT NULL,
    description  text NOT NULL DEFAULT '',
    -- Nulo: el origen no dice cuánto ocupa.
    size_bytes   bigint,
    -- La que tenía en el origen al listar.
    visibility   text NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'internal', 'public')),
    is_archived  boolean NOT NULL DEFAULT false,
    is_fork      boolean NOT NULL DEFAULT false,
    is_empty     boolean NOT NULL DEFAULT false,
    selected     boolean NOT NULL DEFAULT false,
    state        text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'running', 'done', 'failed', 'canceled')),
    migration_id uuid REFERENCES migrations (id) ON DELETE SET NULL,
    error        text NOT NULL DEFAULT '',
    updated_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (batch_id, path)
);
CREATE INDEX account_import_repos_batch_idx ON account_import_repos (batch_id, position);
CREATE INDEX account_import_repos_migration_idx ON account_import_repos (migration_id) WHERE migration_id IS NOT NULL;

SELECT jighub_rls_aplicar('account_imports', NULL, NULL, 'estricta');
SELECT jighub_rls_aplicar('account_import_repos', 'batch_id', 'account_imports', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('account_import_repos');
SELECT jighub_rls_quitar('account_imports');
DROP TABLE account_import_repos;
DROP TABLE account_imports;
