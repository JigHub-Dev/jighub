-- +goose Up
-- Fragmentos sueltos (docs/diseno/fragmentos.md): archivos de texto de una persona, sin proyecto. No son de ninguna
-- organización: `org_id` queda siempre nulo y, con la RLS en modo «anulable», solo los ve el modo mantenimiento. Así ninguna
-- consulta fijada a una organización los alcanza; quién ve cada uno lo decide internal/fragmentos.

CREATE TABLE snippets (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    -- La dirección: 128 bits al azar, para todos. En los secretos es además lo único que protege.
    key             text NOT NULL UNIQUE CHECK (key ~ '^[A-Za-z0-9_-]{22}$'),
    owner_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE, -- siempre una persona
    created_by      uuid REFERENCES users (id) ON DELETE SET NULL,         -- ella o un agente suyo
    created_by_name text NOT NULL,
    agent           boolean NOT NULL DEFAULT false,
    visibility      text NOT NULL CHECK (visibility IN ('secreto', 'privado', 'publico')),
    description     text NOT NULL DEFAULT '' CHECK (char_length(description) <= 500),
    rev             integer NOT NULL DEFAULT 1,
    content_rev     integer NOT NULL DEFAULT 1,
    forked_from     uuid REFERENCES snippets (id) ON DELETE SET NULL,
    forked_owner    uuid REFERENCES users (id) ON DELETE SET NULL,
    hidden_at       timestamptz,
    hidden_reason   text NOT NULL DEFAULT '',
    hidden_by       uuid REFERENCES users (id) ON DELETE SET NULL,
    deleted_at      timestamptz, -- solo mientras tiene un reporte abierto; después se elimina de verdad
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX snippets_owner_idx ON snippets (owner_id, updated_at DESC, id);
CREATE INDEX snippets_forked_idx ON snippets (forked_from) WHERE forked_from IS NOT NULL;

-- Cada versión guarda los archivos enteros: [{"name": "...", "content": "..."}].
CREATE TABLE snippet_versions (
    id          bigserial PRIMARY KEY,
    snippet_id  uuid NOT NULL REFERENCES snippets (id) ON DELETE CASCADE,
    rev         integer NOT NULL,
    description text NOT NULL DEFAULT '',
    files       jsonb NOT NULL,
    bytes       integer NOT NULL,
    by_id       uuid REFERENCES users (id) ON DELETE SET NULL,
    by_name     text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (snippet_id, rev)
);
CREATE INDEX snippet_versions_by_idx ON snippet_versions (by_id, created_at);

CREATE TABLE snippet_comments (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    snippet_id  uuid NOT NULL REFERENCES snippets (id) ON DELETE CASCADE,
    author_id   uuid REFERENCES users (id) ON DELETE SET NULL,
    author_name text NOT NULL,
    agent       boolean NOT NULL DEFAULT false,
    body        text NOT NULL,
    hidden_at   timestamptz,
    deleted_at  timestamptz, -- igual que en snippets
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX snippet_comments_snippet_idx ON snippet_comments (snippet_id, created_at, id);
CREATE INDEX snippet_comments_author_idx ON snippet_comments (author_id, created_at);

SELECT jighub_rls_aplicar('snippets', NULL, NULL, 'anulable');
SELECT jighub_rls_aplicar('snippet_versions', NULL, NULL, 'anulable');
SELECT jighub_rls_aplicar('snippet_comments', NULL, NULL, 'anulable');

-- +goose Down
DROP TABLE snippet_comments;
DROP TABLE snippet_versions;
DROP TABLE snippets;
