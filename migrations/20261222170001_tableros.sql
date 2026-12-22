-- +goose Up
-- Tableros de planificación: el nivel por encima de la lista y el tablero simple de issues (docs/TABLEROS.md).
-- Un tablero es de una organización y reúne issues de cualquiera de sus proyectos de jig (o ítems borrador), con campos propios,
-- iteraciones y vistas guardadas (tabla, tablero, hoja de ruta). El estado de un issue no se copia: se lee vivo de `issues`.

CREATE TABLE board_numbers (
    org_id      uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    last_number integer NOT NULL DEFAULT 0
);

CREATE TABLE boards (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id          uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    number          integer NOT NULL,
    title           text NOT NULL CHECK (title = btrim(title) AND char_length(title) BETWEEN 1 AND 80),
    description     text NOT NULL DEFAULT '' CHECK (char_length(description) <= 2000),
    -- Quién lo ve: private (solo mantenedores y dueños de la organización), internal (toda la organización) o public.
    -- Nunca amplía lo que se ve de un issue: cada ítem hereda la visibilidad de su proyecto.
    visibility      text NOT NULL DEFAULT 'internal' CHECK (visibility IN ('private', 'internal', 'public')),
    created_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    created_by_name text NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    -- Un tablero cerrado se conserva pero no admite cambios.
    closed_at       timestamptz,
    CONSTRAINT boards_number_key UNIQUE (org_id, number)
);

-- Ítems: un issue de cualquier proyecto de la organización, o un borrador con solo título que se puede convertir en issue.
CREATE TABLE board_items (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    board_id     uuid NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
    project_id   uuid,
    issue_number integer,
    title        text NOT NULL DEFAULT '',
    body         text NOT NULL DEFAULT '' CHECK (char_length(body) <= 20000),
    position     double precision NOT NULL,
    added_by     text NOT NULL,
    added_at     timestamptz NOT NULL DEFAULT now(),
    -- Último estado del issue que vio la automatización (open | closed); sirve para aplicar «al cerrarse» una sola vez.
    seen_state   text CHECK (seen_state IN ('open', 'closed')),
    CONSTRAINT board_items_issue_fk FOREIGN KEY (project_id, issue_number) REFERENCES issues (project_id, number) ON DELETE CASCADE,
    CONSTRAINT board_items_shape CHECK (
        (project_id IS NULL AND issue_number IS NULL AND char_length(title) BETWEEN 1 AND 200)
        OR (project_id IS NOT NULL AND issue_number IS NOT NULL))
);
CREATE UNIQUE INDEX board_items_issue_key ON board_items (board_id, project_id, issue_number) WHERE project_id IS NOT NULL;
CREATE INDEX board_items_board_idx ON board_items (board_id, position);
CREATE INDEX board_items_issue_idx ON board_items (project_id, issue_number) WHERE project_id IS NOT NULL;

-- Campos propios. Los integrados (título, estado, asignados, etiquetas, hito, proyecto, tipo, columna) no se guardan aquí.
CREATE TABLE board_fields (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    board_id   uuid NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
    name       text NOT NULL CHECK (name = btrim(name) AND char_length(name) BETWEEN 1 AND 40 AND name !~ '[":\r\n\t]'),
    kind       text NOT NULL CHECK (kind IN ('text', 'number', 'date', 'select', 'iteration')),
    position   integer NOT NULL DEFAULT 0,
    -- Solo para iteration: duración en días de cada iteración nueva y fecha de inicio de la primera.
    iter_days  integer CHECK (iter_days BETWEEN 1 AND 90),
    iter_start date,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT board_fields_iteration_shape CHECK ((kind = 'iteration') = (iter_days IS NOT NULL AND iter_start IS NOT NULL))
);
CREATE UNIQUE INDEX board_fields_name_key ON board_fields (board_id, lower(name));

CREATE TABLE board_options (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    field_id    uuid NOT NULL REFERENCES board_fields (id) ON DELETE CASCADE,
    name        text NOT NULL CHECK (name = btrim(name) AND char_length(name) BETWEEN 1 AND 40),
    color       text NOT NULL DEFAULT '6b7280' CHECK (color ~ '^[0-9a-f]{6}$'),
    description text NOT NULL DEFAULT '' CHECK (char_length(description) <= 200),
    position    integer NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX board_options_name_key ON board_options (field_id, lower(name));

-- Iteraciones: consecutivas, cada una con su inicio y duración (generadas desde la fecha y duración del campo).
CREATE TABLE board_iterations (
    id       uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    field_id uuid NOT NULL REFERENCES board_fields (id) ON DELETE CASCADE,
    title    text NOT NULL CHECK (title = btrim(title) AND char_length(title) BETWEEN 1 AND 60),
    start_on date NOT NULL,
    days     integer NOT NULL CHECK (days BETWEEN 1 AND 90),
    position integer NOT NULL DEFAULT 0
);
CREATE INDEX board_iterations_field_idx ON board_iterations (field_id, start_on);

-- Valores: una fila por (ítem, campo) con exactamente uno de los cinco tipos. Sin valor, no hay fila.
CREATE TABLE board_values (
    item_id      uuid NOT NULL REFERENCES board_items (id) ON DELETE CASCADE,
    field_id     uuid NOT NULL REFERENCES board_fields (id) ON DELETE CASCADE,
    text_value   text CHECK (char_length(text_value) <= 2000),
    number_value double precision,
    date_value   date,
    option_id    uuid REFERENCES board_options (id) ON DELETE CASCADE,
    iteration_id uuid REFERENCES board_iterations (id) ON DELETE CASCADE,
    updated_by   text NOT NULL DEFAULT '',
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (item_id, field_id),
    CONSTRAINT board_values_one CHECK (num_nonnulls(text_value, number_value, date_value, option_id, iteration_id) = 1)
);
CREATE INDEX board_values_field_idx ON board_values (field_id);

-- Vistas guardadas por tablero. La configuración (columnas, orden, agrupar, filtro, campo de columnas) es JSON.
CREATE TABLE board_views (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    board_id   uuid NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
    name       text NOT NULL CHECK (name = btrim(name) AND char_length(name) BETWEEN 1 AND 40),
    layout     text NOT NULL CHECK (layout IN ('table', 'board', 'roadmap')),
    position   integer NOT NULL DEFAULT 0,
    config     jsonb NOT NULL DEFAULT '{}',
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX board_views_board_idx ON board_views (board_id, position);

-- Automatización mínima: al añadirse un issue, al cerrarse (también por land en @verde) o al reabrirse, un campo de
-- selección pasa a la opción elegida.
CREATE TABLE board_rules (
    board_id  uuid NOT NULL REFERENCES boards (id) ON DELETE CASCADE,
    trigger   text NOT NULL CHECK (trigger IN ('added', 'closed', 'reopened')),
    field_id  uuid NOT NULL REFERENCES board_fields (id) ON DELETE CASCADE,
    option_id uuid NOT NULL REFERENCES board_options (id) ON DELETE CASCADE,
    PRIMARY KEY (board_id, trigger)
);

-- +goose Down
DROP TABLE board_rules;
DROP TABLE board_views;
DROP TABLE board_values;
DROP TABLE board_iterations;
DROP TABLE board_options;
DROP TABLE board_fields;
DROP TABLE board_items;
DROP TABLE boards;
DROP TABLE board_numbers;
