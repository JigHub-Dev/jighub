-- +goose Up
-- Espejo entrante (docs/ESPEJO-ENTRANTE.md): un proyecto que sigue viviendo en un repositorio git remoto se mantiene al día en jig.
-- Un espejo por proyecto. El token de un repositorio privado se guarda cifrado (AES-GCM, la misma caja que las importaciones) mientras
-- el espejo viva; nunca vuelve a la página.
CREATE TABLE project_mirrors (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id            uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    project_id        uuid NOT NULL UNIQUE REFERENCES projects (id) ON DELETE CASCADE,
    url               text NOT NULL,
    branch            text NOT NULL,
    token_sealed      bytea,
    interval_secs     integer NOT NULL DEFAULT 900 CHECK (interval_secs >= 300),
    status            text NOT NULL DEFAULT 'activo' CHECK (status IN ('activo', 'pausado')),
    pause_reason      text NOT NULL DEFAULT '',
    error             text NOT NULL DEFAULT '',
    last_upstream_sha text NOT NULL DEFAULT '',
    last_head         text NOT NULL DEFAULT '',
    last_tx           bigint NOT NULL DEFAULT 0,
    last_synced_at    timestamptz,
    last_count        integer NOT NULL DEFAULT 0,
    next_run_at       timestamptz NOT NULL DEFAULT now(),
    running_since     timestamptz,
    created_by        uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX project_mirrors_due_idx ON project_mirrors (next_run_at) WHERE status = 'activo';

-- Historial corto de corridas (se conservan las últimas 50 por espejo).
CREATE TABLE project_mirror_runs (
    id          bigserial PRIMARY KEY,
    mirror_id   uuid NOT NULL REFERENCES project_mirrors (id) ON DELETE CASCADE,
    trigger     text NOT NULL DEFAULT 'intervalo' CHECK (trigger IN ('intervalo', 'manual')),
    result      text NOT NULL CHECK (result IN ('ok', 'sin_novedades', 'pausado', 'fallido')),
    commits     integer NOT NULL DEFAULT 0,
    from_sha    text NOT NULL DEFAULT '',
    to_sha      text NOT NULL DEFAULT '',
    message     text NOT NULL DEFAULT '',
    started_at  timestamptz NOT NULL DEFAULT now(),
    finished_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX project_mirror_runs_idx ON project_mirror_runs (mirror_id, id DESC);

-- +goose Down
DROP TABLE project_mirror_runs;
DROP TABLE project_mirrors;
