-- +goose Up
-- Base de jighub: cuentas, organizaciones, proyectos (que apuntan a un proyecto de jigd) y el índice reconstruible del tronco.

-- gen_random_uuid() es nativa desde PostgreSQL 13: no hace falta ninguna extensión.

CREATE TABLE users (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    handle       text NOT NULL,
    display_name text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT users_handle_format CHECK (handle ~ '^[a-z0-9][a-z0-9-]{1,38}$')
);
CREATE UNIQUE INDEX users_handle_key ON users (handle);

-- Passkeys (WebAuthn). La credencial completa de go-webauthn va en `credential` (JSON); `credential_id` se indexa para entrar sin usuario.
CREATE TABLE webauthn_credentials (
    credential_id bytea PRIMARY KEY,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name          text NOT NULL,
    credential    jsonb NOT NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_used_at  timestamptz
);
CREATE INDEX webauthn_credentials_user_idx ON webauthn_credentials (user_id);

-- Ceremonias de WebAuthn en curso (registro o entrada): datos de sesión de go-webauthn con vencimiento corto.
CREATE TABLE auth_ceremonies (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    kind       text NOT NULL CHECK (kind IN ('registro', 'entrada')),
    user_id    uuid REFERENCES users (id) ON DELETE CASCADE,
    data       jsonb NOT NULL,
    expires_at timestamptz NOT NULL
);
CREATE INDEX auth_ceremonies_expires_idx ON auth_ceremonies (expires_at);

-- Sesiones: la cookie lleva un token aleatorio y aquí solo se guarda su SHA-256.
CREATE TABLE sessions (
    token_hash   bytea PRIMARY KEY,
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    user_agent   text NOT NULL DEFAULT ''
);
CREATE INDEX sessions_user_idx ON sessions (user_id);
CREATE INDEX sessions_expires_idx ON sessions (expires_at);

CREATE TABLE organizations (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    slug       text NOT NULL,
    name       text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT organizations_slug_format CHECK (slug ~ '^[a-z0-9][a-z0-9-]{1,38}$')
);
CREATE UNIQUE INDEX organizations_slug_key ON organizations (slug);

CREATE TABLE org_members (
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    role       text NOT NULL CHECK (role IN ('owner', 'member')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, user_id)
);

-- Un proyecto de jighub apunta a un proyecto de jigd (`jigd_project`). Lo que jig ya sabe no se duplica como verdad.
CREATE TABLE projects (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id       uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    slug         text NOT NULL,
    name         text NOT NULL,
    description  text NOT NULL DEFAULT '',
    jigd_project text NOT NULL,
    visibility   text NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'public')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT projects_slug_format CHECK (slug ~ '^[a-z0-9][a-z0-9._-]{0,60}$')
);
CREATE UNIQUE INDEX projects_org_slug_key ON projects (org_id, slug);
CREATE UNIQUE INDEX projects_jigd_key ON projects (org_id, jigd_project);

-- Índice reconstruible del tronco: metadatos de cada @N para listar sin llamar a jigd. Se rehace desde `log`.
CREATE TABLE trunk_index (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tx         bigint NOT NULL,
    parent     bigint NOT NULL,
    kind       text NOT NULL CHECK (kind IN ('import', 'land', 'revert')),
    of_tx      bigint,
    agent      text NOT NULL,
    model      text,
    human      text,
    motive     text NOT NULL,
    task       text NOT NULL,
    folder     text NOT NULL,
    files      integer NOT NULL,
    has_notes  boolean NOT NULL,
    landed_at  timestamptz NOT NULL,
    PRIMARY KEY (project_id, tx)
);

CREATE TABLE trunk_index_state (
    project_id   uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    indexed_tip  bigint NOT NULL,
    refreshed_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE trunk_index_state;
DROP TABLE trunk_index;
DROP TABLE projects;
DROP TABLE org_members;
DROP TABLE organizations;
DROP TABLE sessions;
DROP TABLE auth_ceremonies;
DROP TABLE webauthn_credentials;
DROP TABLE users;
