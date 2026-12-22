-- +goose Up
-- Capa de comunidad (docs/diseno/COMUNIDAD.md): presentación de proyectos, estrellas, observar, seguir, derivados, reputación
-- interna, moderación (reportes y bloqueos) y discusiones por proyecto.

-- ---- proyectos: presentación pública y origen de un derivado ----
ALTER TABLE projects
    ADD COLUMN topics            text[] NOT NULL DEFAULT '{}',
    ADD COLUMN listed            boolean NOT NULL DEFAULT false,   -- pide aparecer en Explorar (solo cuenta si es público)
    ADD COLUMN homepage          text NOT NULL DEFAULT '',
    ADD COLUMN origin_project_id uuid REFERENCES projects (id) ON DELETE SET NULL,
    ADD COLUMN origin_tx         bigint,                            -- @N del original en el que se cortó
    ADD COLUMN fork_state        text CHECK (fork_state IN ('pendiente', 'listo')), -- pendiente = falta copiar la historia (P6 de jig)
    ADD COLUMN fork_via          text CHECK (fork_via IN ('rodeo', 'copia')),
    ADD COLUMN discussions_on    boolean NOT NULL DEFAULT true,
    ADD CONSTRAINT projects_topics_max CHECK (cardinality(topics) <= 12);
CREATE INDEX projects_topics_idx ON projects USING gin (topics);
CREATE INDEX projects_origin_idx ON projects (origin_project_id) WHERE origin_project_id IS NOT NULL;

ALTER TABLE organizations
    ADD COLUMN description text NOT NULL DEFAULT '',
    ADD COLUMN website     text NOT NULL DEFAULT '';

-- ---- perfiles: una persona puede ocultar el suyo; el de un agente es público solo si su responsable lo activa ----
ALTER TABLE users
    ADD COLUMN profile_hidden boolean NOT NULL DEFAULT false,
    ADD COLUMN agent_public   boolean NOT NULL DEFAULT false,
    ADD COLUMN declared_model text NOT NULL DEFAULT '';

-- ---- estrellas ----
CREATE TABLE stars (
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, project_id)
);
CREATE INDEX stars_project_idx ON stars (project_id, created_at DESC);

-- ---- observar: se apoya en project_subscriptions (niveles todo / excepciones / silencio). `explicit` distingue a quien
-- pulsó «Observar» de quien solo tiene una fila por haber guardado sus avisos. Observador = explicit y nivel distinto de silencio.
ALTER TABLE project_subscriptions ADD COLUMN explicit boolean NOT NULL DEFAULT false;
CREATE INDEX project_subscriptions_watch_idx ON project_subscriptions (project_id) WHERE explicit;

-- ---- seguir a una persona, un agente o una organización ----
CREATE TABLE follows (
    follower_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    followee_user_id uuid REFERENCES users (id) ON DELETE CASCADE,
    followee_org_id  uuid REFERENCES organizations (id) ON DELETE CASCADE,
    created_at       timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT follows_one_target CHECK (num_nonnulls(followee_user_id, followee_org_id) = 1)
);
CREATE UNIQUE INDEX follows_user_key ON follows (follower_id, followee_user_id) WHERE followee_user_id IS NOT NULL;
CREATE UNIQUE INDEX follows_org_key ON follows (follower_id, followee_org_id) WHERE followee_org_id IS NOT NULL;
CREATE INDEX follows_followee_user_idx ON follows (followee_user_id) WHERE followee_user_id IS NOT NULL;
CREATE INDEX follows_followee_org_idx ON follows (followee_org_id) WHERE followee_org_id IS NOT NULL;

-- ---- reputación interna (COMUNIDAD §6.6 y decisión 8): solo mueve cupos y prioridades; en público van solo hechos ----
-- Marcas que suma o resta quien modera. Los hechos de jig (lands que siguen, revertidos con la persona como culpable) se
-- leen del índice del tronco al calcular.
CREATE TABLE reputation_marks (
    id         bigserial PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE, -- el responsable (persona), no el agente
    kind       text NOT NULL CHECK (kind IN ('spam', 'reporte-confirmado', 'propuesta-unida', 'propuesta-spam', 'ajuste')),
    weight     integer NOT NULL,
    project_id uuid REFERENCES projects (id) ON DELETE SET NULL,
    ref        text NOT NULL DEFAULT '',
    note       text NOT NULL DEFAULT '',
    created_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX reputation_marks_user_idx ON reputation_marks (user_id, created_at DESC);

CREATE TABLE reputation (
    user_id     uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    level       text NOT NULL CHECK (level IN ('nuevo', 'conocido', 'confianza')),
    score       integer NOT NULL,
    kept        integer NOT NULL DEFAULT 0,
    reverted    integer NOT NULL DEFAULT 0,
    merged      integer NOT NULL DEFAULT 0,
    marks       integer NOT NULL DEFAULT 0,
    computed_at timestamptz NOT NULL DEFAULT now()
);

-- ---- moderación ----
CREATE TABLE user_blocks (
    blocker_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    blocked_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (blocker_id, blocked_id),
    CONSTRAINT user_blocks_not_self CHECK (blocker_id <> blocked_id)
);
CREATE INDEX user_blocks_blocked_idx ON user_blocks (blocked_id);

-- Bloqueo dentro de un proyecto, a cargo de quien lo mantiene: la persona (o el agente y su responsable) no comenta,
-- no abre discusiones ni estrella ese proyecto.
CREATE TABLE project_blocks (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    reason     text NOT NULL DEFAULT '',
    created_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, user_id)
);

CREATE TABLE reports (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    reporter_id    uuid REFERENCES users (id) ON DELETE SET NULL,
    target_kind    text NOT NULL CHECK (target_kind IN ('user', 'project', 'discussion', 'comment')),
    target_id      text NOT NULL,
    target_label   text NOT NULL DEFAULT '',    -- cómo se llamaba al reportarlo (el contenido puede cambiar o borrarse)
    target_href    text NOT NULL DEFAULT '',
    target_user_id uuid REFERENCES users (id) ON DELETE SET NULL, -- quien responde del contenido
    project_id     uuid REFERENCES projects (id) ON DELETE CASCADE, -- dónde se atiende; nulo = administración de la instalación
    reason         text NOT NULL CHECK (reason IN ('spam', 'abuso', 'seguridad', 'derechos', 'otro')),
    detail         text NOT NULL DEFAULT '',
    state          text NOT NULL DEFAULT 'abierto' CHECK (state IN ('abierto', 'resuelto', 'descartado')),
    resolution     text NOT NULL DEFAULT '' CHECK (resolution IN ('', 'ocultado', 'aviso', 'bloqueo', 'sin-accion')),
    resolution_note text NOT NULL DEFAULT '',
    resolved_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    resolved_at    timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX reports_open_project_idx ON reports (project_id, created_at DESC) WHERE state = 'abierto';
CREATE INDEX reports_open_instance_idx ON reports (created_at DESC) WHERE state = 'abierto' AND project_id IS NULL;
CREATE INDEX reports_reporter_idx ON reports (reporter_id, created_at DESC);
CREATE INDEX reports_target_user_idx ON reports (target_user_id) WHERE target_user_id IS NOT NULL;

-- ---- discusiones: foro ligero por proyecto; la conversación de cada una es el módulo conv con el tipo «discussion» ----
CREATE TABLE discussion_categories (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    slug        text NOT NULL,
    name        text NOT NULL,
    description text NOT NULL DEFAULT '',
    kind        text NOT NULL DEFAULT 'general' CHECK (kind IN ('general', 'pregunta', 'anuncio')), -- pregunta: se marca una respuesta; anuncio: solo mantenedores abren
    position    integer NOT NULL DEFAULT 0,
    CONSTRAINT discussion_categories_slug CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,38}$')
);
CREATE UNIQUE INDEX discussion_categories_slug_key ON discussion_categories (project_id, slug);

CREATE TABLE discussions (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id       uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    number           integer NOT NULL,
    category_id      uuid NOT NULL REFERENCES discussion_categories (id) ON DELETE RESTRICT,
    title            text NOT NULL,
    author_id        uuid REFERENCES users (id) ON DELETE SET NULL,
    author_name      text NOT NULL,
    state            text NOT NULL DEFAULT 'abierta' CHECK (state IN ('abierta', 'cerrada')),
    locked           boolean NOT NULL DEFAULT false,
    pinned           boolean NOT NULL DEFAULT false,
    hidden           boolean NOT NULL DEFAULT false,
    answer_comment_id uuid,
    created_at       timestamptz NOT NULL DEFAULT now(),
    last_activity_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT discussions_title_len CHECK (char_length(title) BETWEEN 3 AND 200)
);
CREATE UNIQUE INDEX discussions_number_key ON discussions (project_id, number);
CREATE INDEX discussions_list_idx ON discussions (project_id, pinned DESC, last_activity_at DESC);
CREATE INDEX discussions_category_idx ON discussions (category_id, last_activity_at DESC);

-- +goose Down
DROP TABLE discussions;
DROP TABLE discussion_categories;
DROP TABLE reports;
DROP TABLE project_blocks;
DROP TABLE user_blocks;
DROP TABLE reputation;
DROP TABLE reputation_marks;
DROP TABLE follows;
DROP INDEX project_subscriptions_watch_idx;
ALTER TABLE project_subscriptions DROP COLUMN explicit;
DROP TABLE stars;
ALTER TABLE users DROP COLUMN declared_model, DROP COLUMN agent_public, DROP COLUMN profile_hidden;
ALTER TABLE organizations DROP COLUMN website, DROP COLUMN description;
ALTER TABLE projects
    DROP CONSTRAINT projects_topics_max,
    DROP COLUMN discussions_on, DROP COLUMN fork_via, DROP COLUMN fork_state, DROP COLUMN origin_tx,
    DROP COLUMN origin_project_id, DROP COLUMN homepage, DROP COLUMN listed, DROP COLUMN topics;
