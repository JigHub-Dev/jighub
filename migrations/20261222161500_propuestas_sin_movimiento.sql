-- +goose Up
-- Propuestas sin movimiento: aviso a los N días sin actividad y cierre automático (reason `stale`) pasado un plazo más.
-- `stale_noticed_at` es cuándo se avisó a la autora; cualquier actividad posterior (comentario o versión) cancela el cierre.
ALTER TABLE proposals ADD COLUMN stale_noticed_at timestamptz;

-- Un proyecto sin fila usa los valores por defecto (30 y 14 días, activado).
CREATE TABLE proposal_settings (
    project_id       uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    stale_enabled    boolean NOT NULL DEFAULT true,
    stale_days       integer NOT NULL DEFAULT 30 CHECK (stale_days BETWEEN 7 AND 365),
    stale_close_days integer NOT NULL DEFAULT 14 CHECK (stale_close_days BETWEEN 1 AND 365),
    updated_at       timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE proposal_settings;
ALTER TABLE proposals DROP COLUMN stale_noticed_at;
