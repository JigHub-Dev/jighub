-- +goose Up
-- Alertas de atasco del enjambre (internal/atasco, docs/diseno/ALERTAS-DE-ATASCO.md). Aditiva.

-- Los umbrales que puso una persona. Sin fila valen los de fábrica; 0 apaga esa alerta.
CREATE TABLE stall_alert_settings (
    project_id      uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    no_land_minutes integer NOT NULL CHECK (no_land_minutes BETWEEN 0 AND 10080),
    red_minutes     integer NOT NULL CHECK (red_minutes BETWEEN 0 AND 10080),
    revert_percent  integer NOT NULL CHECK (revert_percent BETWEEN 0 AND 100),
    repeat_count    integer NOT NULL CHECK (repeat_count BETWEEN 0 AND 20),
    updated_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at      timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('stall_alert_settings', 'project_id', 'projects', 'estricta');

-- Un episodio por fila: abierta mientras dura, con closed_at cuando pasó.
CREATE TABLE stall_alerts (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    kind       text NOT NULL CHECK (kind IN ('no_land', 'red', 'reverts', 'file', 'issue')),
    subject    text NOT NULL DEFAULT '', -- la ruta del archivo o «#N»; vacío en las del proyecto
    title      text NOT NULL,
    detail     text NOT NULL,            -- qué mirar
    path       text NOT NULL,            -- la pantalla, detrás de /organización/proyecto
    quiet      boolean NOT NULL DEFAULT false, -- ya se había avisado por otra vía: se enseña sin avisar otra vez
    since_at   timestamptz NOT NULL,
    opened_at  timestamptz NOT NULL DEFAULT now(),
    closed_at  timestamptz
);
-- md5: una ruta larga no cabe en la clave de un índice.
CREATE UNIQUE INDEX stall_alerts_open ON stall_alerts (project_id, kind, md5(subject)) WHERE closed_at IS NULL;
CREATE INDEX stall_alerts_recent ON stall_alerts (project_id, opened_at DESC);
SELECT jighub_rls_aplicar('stall_alerts', 'project_id', 'projects', 'estricta');

-- Lo que la comprobación recuerda entre una pasada y la siguiente.
CREATE TABLE stall_watch (
    project_id    uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    event_cursor  bigint NOT NULL DEFAULT 0,      -- hasta dónde se leyó el diario de jig
    conflicts     jsonb NOT NULL DEFAULT '{}',    -- choques del último día por archivo: horas y agentes
    working_since timestamptz,                    -- desde cuándo hay trabajo y agentes activos sin interrupción
    checked_at    timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('stall_watch', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('stall_watch');
DROP TABLE stall_watch;
SELECT jighub_rls_quitar('stall_alerts');
DROP TABLE stall_alerts;
SELECT jighub_rls_quitar('stall_alert_settings');
DROP TABLE stall_alert_settings;
