-- +goose Up
-- Issues: número propio por proyecto (compartido con las propuestas: `#N` es siempre un issue o una propuesta), estado con
-- motivo, asignados (personas y agentes), hitos, y el enlace con los lands de jig (`fixes #12` cierra al entrar en @verde).
-- La conversación, las etiquetas, las reacciones y los avisos son los de internal/conv y internal/labels (sujeto 'issue').

-- Numeración por proyecto. Issues y propuestas toman el siguiente número de aquí (internal/issues.NextNumber).
CREATE TABLE project_numbers (
    project_id  uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    last_number integer NOT NULL DEFAULT 0
);

CREATE TABLE milestones (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    title       text NOT NULL CHECK (title = btrim(title) AND char_length(title) BETWEEN 1 AND 80 AND title !~ '[",\r\n\t]'),
    description text NOT NULL DEFAULT '',
    due_on      date,
    state       text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'closed')),
    created_by  text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    closed_at   timestamptz
);
CREATE UNIQUE INDEX milestones_title_key ON milestones (project_id, lower(title));

CREATE TABLE issues (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    number        integer NOT NULL,
    title         text NOT NULL CHECK (title = btrim(title) AND char_length(title) BETWEEN 1 AND 200),
    -- Tipo que viene de la plantilla: issue | pregunta | idea.
    kind          text NOT NULL DEFAULT 'issue' CHECK (kind IN ('issue', 'pregunta', 'idea')),
    state         text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'closed')),
    -- Motivo del cierre: resuelto, no se hará o duplicado (con el número que lo duplica).
    close_reason  text CHECK (close_reason IN ('resolved', 'not_planned', 'duplicate')),
    duplicate_of  integer,
    -- Columna del tablero mientras está abierto (el cerrado es la última columna).
    status        text NOT NULL DEFAULT 'todo' CHECK (status IN ('todo', 'doing', 'review')),
    -- Un mantenedor lo marcó como aceptado (lo pide `exige-issue-aceptada` de las propuestas).
    accepted      boolean NOT NULL DEFAULT false,
    author_kind   text NOT NULL CHECK (author_kind IN ('user', 'agent', 'system')),
    author_id     uuid REFERENCES users (id) ON DELETE SET NULL,
    author_name   text NOT NULL,
    milestone_id  uuid REFERENCES milestones (id) ON DELETE SET NULL,
    locked        boolean NOT NULL DEFAULT false,
    lock_reason   text NOT NULL DEFAULT '' CHECK (lock_reason IN ('', 'resuelto', 'ruido', 'fuera-de-tema', 'acalorado')),
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    closed_at     timestamptz,
    closed_by     text,
    -- El @N que lo cerró (cierre por land) y el que lo reabrió al revertirse.
    closed_by_tx  bigint,
    CONSTRAINT issues_number_key UNIQUE (project_id, number),
    CONSTRAINT issues_closed_shape CHECK ((state = 'closed') = (close_reason IS NOT NULL)),
    CONSTRAINT issues_duplicate_shape CHECK (duplicate_of IS NULL OR close_reason = 'duplicate')
);
CREATE INDEX issues_list_idx ON issues (project_id, state, updated_at DESC);
CREATE INDEX issues_milestone_idx ON issues (milestone_id) WHERE milestone_id IS NOT NULL;
CREATE INDEX issues_author_idx ON issues (project_id, lower(author_name));

-- Asignados: personas o agentes. Un agente se identifica por su nombre en jig; si tiene cuenta, user_id lo une a su responsable.
CREATE TABLE issue_assignees (
    issue_id    uuid NOT NULL REFERENCES issues (id) ON DELETE CASCADE,
    name        text NOT NULL,
    kind        text NOT NULL CHECK (kind IN ('person', 'agent')),
    user_id     uuid REFERENCES users (id) ON DELETE CASCADE,
    assigned_by text NOT NULL,
    assigned_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (issue_id, name)
);
CREATE INDEX issue_assignees_name_idx ON issue_assignees (lower(name));

-- Enlace con los lands de jig. `fixes` sale de «fixes #12» (o «corrige/cierra/resuelve») en el motivo o las notas del land;
-- `refs` de cualquier otra mención `#12` o de la tarea de jig (`jig start "… #12"`). Un `fixes` pasa por:
--   pending (el land entró, falta @verde) → closed (cerró el issue al entrar en @verde) → reverted (el @N se revirtió y el issue se reabrió)
--   o 'skipped' (el issue ya estaba cerrado por otra razón).
CREATE TABLE issue_land_links (
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    issue_number integer NOT NULL,
    tx           bigint NOT NULL,
    rel          text NOT NULL CHECK (rel IN ('fixes', 'refs')),
    state        text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'closed', 'reverted', 'skipped')),
    created_at   timestamptz NOT NULL DEFAULT now(),
    applied_at   timestamptz,
    PRIMARY KEY (project_id, issue_number, tx, rel)
);
CREATE INDEX issue_land_links_tx_idx ON issue_land_links (project_id, tx);
CREATE INDEX issue_land_links_pending_idx ON issue_land_links (project_id, state) WHERE rel = 'fixes' AND state IN ('pending', 'closed');

-- Hasta qué @N se han leído los lands para buscar `#N` (se avanza a medida que el índice del tronco crece).
CREATE TABLE issue_scan_state (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    scanned_tx bigint NOT NULL DEFAULT 0
);

-- Los avisos de la conversación ganan los de issues: asignación, cierre por land y reapertura.
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check CHECK (kind IN ('mention', 'reply', 'ref', 'review', 'assigned', 'closed', 'reopened'));

-- +goose Down
ALTER TABLE conv_notices DROP CONSTRAINT conv_notices_kind_check;
ALTER TABLE conv_notices ADD CONSTRAINT conv_notices_kind_check CHECK (kind IN ('mention', 'reply', 'ref', 'review'));
DROP TABLE issue_scan_state;
DROP TABLE issue_land_links;
DROP TABLE issue_assignees;
DROP TABLE issues;
DROP TABLE milestones;
DROP TABLE project_numbers;
