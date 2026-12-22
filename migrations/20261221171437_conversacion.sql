-- +goose Up
-- Conversación reutilizable (comentarios, hilos, reacciones, línea de tiempo, referencias, avisos), etiquetas y revisión posterior.
--
-- Todo cuelga de un "sujeto": (proyecto, tipo, clave). Un land es ('land', '13'); Issues y Propuestas usarán 'issue' y
-- 'proposal' con su número. El módulo no sabe nada de cada tipo: lo describe quien lo registra (internal/conv, Kinds).

CREATE TABLE conv_comments (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    subject_kind  text NOT NULL,
    subject_key   text NOT NULL,
    -- 'description' es la descripción larga del sujeto (una por sujeto); lleva reacciones, historial y referencias como un comentario.
    role          text NOT NULL DEFAULT 'comment' CHECK (role IN ('comment', 'description')),
    -- NULL en la raíz de un hilo; las respuestas apuntan a la raíz (los hilos son de un solo nivel).
    thread_id     uuid REFERENCES conv_comments (id) ON DELETE CASCADE,
    author_kind   text NOT NULL CHECK (author_kind IN ('user', 'agent', 'system')),
    author_id     uuid REFERENCES users (id) ON DELETE SET NULL,
    author_name   text NOT NULL,
    body          text NOT NULL,
    -- Comentario por línea del diff (solo en la raíz del hilo): dónde está y el contexto del diff en ese momento.
    anchor_tx     bigint,
    anchor_path   text,
    anchor_side   text CHECK (anchor_side IN ('old', 'new')),
    anchor_line   integer,
    anchor_ctx    jsonb,
    resolved_at   timestamptz,
    resolved_by   text,
    rev           integer NOT NULL DEFAULT 1,
    created_at    timestamptz NOT NULL DEFAULT now(),
    edited_at     timestamptz,
    deleted_at    timestamptz,
    deleted_by    text,
    CONSTRAINT conv_comments_subject_kind CHECK (subject_kind ~ '^[a-z][a-z-]{1,30}$'),
    CONSTRAINT conv_comments_anchor_all CHECK ((anchor_path IS NULL) = (anchor_line IS NULL) AND (anchor_path IS NULL) = (anchor_side IS NULL)),
    CONSTRAINT conv_comments_description_root CHECK (role <> 'description' OR (thread_id IS NULL AND anchor_path IS NULL))
);
CREATE UNIQUE INDEX conv_description_key ON conv_comments (project_id, subject_kind, subject_key) WHERE role = 'description';
CREATE INDEX conv_comments_subject_idx ON conv_comments (project_id, subject_kind, subject_key, created_at);
CREATE INDEX conv_comments_thread_idx ON conv_comments (thread_id) WHERE thread_id IS NOT NULL;
CREATE INDEX conv_comments_author_idx ON conv_comments (author_id) WHERE author_id IS NOT NULL;

-- Historial: cada edición o borrado guarda el texto que había antes (rev = la revisión que se reemplazó).
CREATE TABLE conv_revisions (
    id         bigserial PRIMARY KEY,
    comment_id uuid NOT NULL REFERENCES conv_comments (id) ON DELETE CASCADE,
    rev        integer NOT NULL,
    body       text NOT NULL,
    action     text NOT NULL CHECK (action IN ('edit', 'delete')),
    by_name    text NOT NULL,
    at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX conv_revisions_comment_idx ON conv_revisions (comment_id, id);

CREATE TABLE conv_reactions (
    comment_id uuid NOT NULL REFERENCES conv_comments (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    emoji      text NOT NULL CHECK (emoji IN ('+1', '-1', 'risa', 'celebrar', 'confuso', 'corazon', 'cohete', 'ojos')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (comment_id, user_id, emoji)
);

-- Línea de tiempo: lo que pasa en un sujeto además de comentarios (etiquetas, revisión, referencias, descripción editada...).
CREATE TABLE conv_events (
    id           bigserial PRIMARY KEY,
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    subject_kind text NOT NULL,
    subject_key  text NOT NULL,
    kind         text NOT NULL,
    actor_kind   text NOT NULL CHECK (actor_kind IN ('user', 'agent', 'system')),
    actor_name   text NOT NULL,
    data         jsonb NOT NULL DEFAULT '{}',
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX conv_events_subject_idx ON conv_events (project_id, subject_kind, subject_key, id);

-- Referencias cruzadas: de dónde (un comentario o la descripción de un sujeto, o el motivo y notas de un land de jig) a qué.
CREATE TABLE conv_refs (
    id                bigserial PRIMARY KEY,
    project_id        uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    source_kind       text NOT NULL,
    source_key        text NOT NULL,
    comment_id        uuid REFERENCES conv_comments (id) ON DELETE CASCADE,
    target_project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    target_kind       text NOT NULL,
    target_key        text NOT NULL,
    created_at        timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX conv_refs_key ON conv_refs (project_id, source_kind, source_key, COALESCE(comment_id, '00000000-0000-0000-0000-000000000000'::uuid), target_project_id, target_kind, target_key);
CREATE INDEX conv_refs_target_idx ON conv_refs (target_project_id, target_kind, target_key);

-- Avisos: menciones, respuestas y referencias dirigidas a una persona (o a un agente por nombre).
CREATE TABLE conv_notices (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    recipient_user_id uuid REFERENCES users (id) ON DELETE CASCADE,
    recipient_agent   text,
    project_id        uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    kind              text NOT NULL CHECK (kind IN ('mention', 'reply', 'ref', 'review')),
    subject_kind      text NOT NULL,
    subject_key       text NOT NULL,
    comment_id        uuid REFERENCES conv_comments (id) ON DELETE CASCADE,
    from_name         text NOT NULL,
    excerpt           text NOT NULL DEFAULT '',
    created_at        timestamptz NOT NULL DEFAULT now(),
    read_at           timestamptz,
    CONSTRAINT conv_notices_recipient CHECK (recipient_user_id IS NOT NULL OR recipient_agent IS NOT NULL)
);
CREATE INDEX conv_notices_user_idx ON conv_notices (recipient_user_id, created_at DESC) WHERE recipient_user_id IS NOT NULL;
CREATE INDEX conv_notices_agent_idx ON conv_notices (project_id, recipient_agent, created_at DESC) WHERE recipient_agent IS NOT NULL;

-- Etiquetas. Con project_id NULL son el juego por defecto de la organización; un proyecto las hereda salvo las que
-- redefine con el mismo nombre.
CREATE TABLE labels (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    project_id  uuid REFERENCES projects (id) ON DELETE CASCADE,
    name        text NOT NULL,
    color       text NOT NULL CHECK (color ~ '^[0-9a-f]{6}$'),
    description text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT labels_name_format CHECK (name = btrim(name) AND char_length(name) BETWEEN 1 AND 50 AND name !~ '[",\r\n\t]')
);
CREATE UNIQUE INDEX labels_org_name_key ON labels (org_id, lower(name)) WHERE project_id IS NULL;
CREATE UNIQUE INDEX labels_project_name_key ON labels (project_id, lower(name)) WHERE project_id IS NOT NULL;

-- Marca que el juego por defecto de la organización ya se sembró (para no resembrarlo si alguien borra todas).
CREATE TABLE labels_seeded (
    org_id    uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    seeded_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE label_applications (
    label_id     uuid NOT NULL REFERENCES labels (id) ON DELETE CASCADE,
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    subject_kind text NOT NULL,
    subject_key  text NOT NULL,
    applied_by   text NOT NULL,
    applied_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (label_id, project_id, subject_kind, subject_key)
);
CREATE INDEX label_applications_subject_idx ON label_applications (project_id, subject_kind, subject_key);

-- Revisión posterior de un land (modelo de jig: se revisa después de unir y nunca bloquea el tronco).
-- state 'ok' = revisado; 'concern' = con reparos (abiertos hasta que alguien los resuelve).
CREATE TABLE land_reviews (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tx           bigint NOT NULL,
    state        text NOT NULL CHECK (state IN ('ok', 'concern')),
    reviewer_kind text NOT NULL CHECK (reviewer_kind IN ('user', 'agent')),
    reviewer_id  uuid REFERENCES users (id) ON DELETE SET NULL,
    reviewer_name text NOT NULL,
    body         text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    resolved_at  timestamptz,
    resolved_by  text,
    resolution   text NOT NULL DEFAULT '',
    -- Petición pendiente hacia jig: la nota se anota aquí hasta que el protocolo deje crearla en jig con autoría delegada.
    jig_note_id  text,
    jig_synced_at timestamptz
);
CREATE INDEX land_reviews_tx_idx ON land_reviews (project_id, tx, created_at);
CREATE INDEX land_reviews_open_idx ON land_reviews (project_id) WHERE state = 'concern' AND resolved_at IS NULL;

-- +goose Down
DROP TABLE land_reviews;
DROP TABLE label_applications;
DROP TABLE labels_seeded;
DROP TABLE labels;
DROP TABLE conv_notices;
DROP TABLE conv_refs;
DROP TABLE conv_events;
DROP TABLE conv_reactions;
DROP TABLE conv_revisions;
DROP TABLE conv_comments;
