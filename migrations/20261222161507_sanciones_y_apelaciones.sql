-- +goose Up
-- Código de conducta con sanciones y apelación (COMUNIDAD §6.10). Cada proyecto declara qué pasos de la escala usa (aviso, límite,
-- bloqueo); quien lo mantiene los aplica desde la cola de reportes o a mano. La persona sancionada ve una nota y puede apelar; la
-- apelación la resuelve otra persona (un segundo mantenedor o quien administra la instalación), con motivo.

-- Un bloqueo puede ser temporal («límite») y recuerda la sanción que lo puso.
ALTER TABLE project_blocks ADD COLUMN expires_at timestamptz, ADD COLUMN sanction_id uuid;

-- Los reportes también se resuelven con un límite temporal.
ALTER TABLE reports DROP CONSTRAINT IF EXISTS reports_resolution_check;
ALTER TABLE reports ADD CONSTRAINT reports_resolution_check CHECK (resolution IN ('', 'ocultado', 'aviso', 'limite', 'bloqueo', 'sin-accion'));

CREATE TABLE project_conduct (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    steps      text[] NOT NULL DEFAULT '{aviso,limite,bloqueo}',
    note       text NOT NULL DEFAULT '' CHECK (char_length(note) <= 1000), -- cómo se aplica el código de conducta; lo ve quien sea sancionado
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT project_conduct_steps CHECK (cardinality(steps) >= 1 AND steps <@ ARRAY['aviso', 'limite', 'bloqueo']::text[])
);

CREATE TABLE sanctions (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE, -- la persona responsable (la raíz): sus agentes comparten la sanción
    level       text NOT NULL CHECK (level IN ('aviso', 'limite', 'bloqueo')),
    note        text NOT NULL DEFAULT '',                              -- lo que lee la persona sancionada
    report_id   uuid REFERENCES reports (id) ON DELETE SET NULL,
    weight      integer NOT NULL DEFAULT 0,                            -- puntos de reputación que costó (para devolverlos si se acepta la apelación)
    expires_at  timestamptz,
    created_by  uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    lifted_at   timestamptz,
    lifted_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    lift_reason text NOT NULL DEFAULT ''
);
CREATE INDEX sanctions_project_idx ON sanctions (project_id, created_at DESC);
CREATE INDEX sanctions_user_idx ON sanctions (user_id, project_id, created_at DESC);

CREATE TABLE appeals (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    sanction_id     uuid NOT NULL REFERENCES sanctions (id) ON DELETE CASCADE,
    project_id      uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id         uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    body            text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 2000),
    state           text NOT NULL DEFAULT 'abierta' CHECK (state IN ('abierta', 'aceptada', 'rechazada')),
    resolution_note text NOT NULL DEFAULT '',
    resolved_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    resolved_at     timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX appeals_sanction_key ON appeals (sanction_id); -- una apelación por sanción
CREATE INDEX appeals_project_idx ON appeals (project_id, state, created_at DESC);

-- +goose Down
DROP TABLE appeals;
DROP TABLE sanctions;
DROP TABLE project_conduct;
ALTER TABLE reports DROP CONSTRAINT IF EXISTS reports_resolution_check;
ALTER TABLE reports ADD CONSTRAINT reports_resolution_check CHECK (resolution IN ('', 'ocultado', 'aviso', 'bloqueo', 'sin-accion'));
ALTER TABLE project_blocks DROP COLUMN sanction_id, DROP COLUMN expires_at;
