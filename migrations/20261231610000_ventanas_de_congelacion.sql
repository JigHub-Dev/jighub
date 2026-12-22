-- Ventanas de congelación (docs/diseno/VENTANAS-DE-CONGELACION.md): fechas en que un tronco, o todo el proyecto, no admite
-- cambios, quién puede saltárselas y los pases que se abrieron con su motivo.
-- jighub:compatible: solo tablas nuevas; la versión anterior no las conoce (y no frena nada).
-- +goose Up
CREATE TABLE freeze_windows (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    -- '' es todo el proyecto; si no, el nombre de un tronco (`principal` u otro).
    trunk        text NOT NULL DEFAULT '' CHECK (char_length(trunk) <= 64),
    starts_at    timestamptz NOT NULL,
    ends_at      timestamptz NOT NULL,
    reason       text NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 500),
    exempt       uuid[] NOT NULL DEFAULT '{}' CHECK (cardinality(exempt) <= 20),
    created_by   uuid REFERENCES users(id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    cancelled_at timestamptz,
    cancelled_by uuid REFERENCES users(id) ON DELETE SET NULL,
    CHECK (ends_at > starts_at)
);
-- Lo que se pregunta en cada token y en cada entrada: las ventanas sin quitar de un proyecto que aún no acabaron.
CREATE INDEX freeze_windows_vivas ON freeze_windows (project_id, ends_at) WHERE cancelled_at IS NULL;

CREATE TABLE freeze_passes (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id uuid NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    window_id  uuid NOT NULL REFERENCES freeze_windows(id) ON DELETE CASCADE,
    user_id    uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    reason     text NOT NULL CHECK (char_length(reason) BETWEEN 1 AND 500),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL
);
CREATE INDEX freeze_passes_de_la_ventana ON freeze_passes (window_id, user_id, expires_at);

SELECT jighub_rls_aplicar('freeze_windows', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('freeze_passes', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('freeze_passes');
SELECT jighub_rls_quitar('freeze_windows');
DROP TABLE freeze_passes;
DROP TABLE freeze_windows;
