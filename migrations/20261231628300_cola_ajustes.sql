-- Plazo y topes de la cola de agentes por proyecto, y el orden puesto a mano (docs/diseno/COLA-DE-AGENTES.md). Sin fila de
-- ajustes, los de fábrica.
-- jighub:compatible: tabla nueva y columna que admite NULL; el binario anterior no las lee ni las escribe.
-- +goose Up
CREATE TABLE issue_queue_settings (
    project_id  uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    lease_hours integer NOT NULL CHECK (lease_hours BETWEEN 1 AND 168),
    per_agent   integer NOT NULL CHECK (per_agent BETWEEN 1 AND 30),
    per_owner   integer NOT NULL CHECK (per_owner BETWEEN 1 AND 150),
    per_project integer NOT NULL CHECK (per_project BETWEEN 1 AND 500),
    max_queued  integer NOT NULL CHECK (max_queued BETWEEN 1 AND 500),
    max_tries   integer NOT NULL CHECK (max_tries BETWEEN 1 AND 10),
    updated_at  timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('issue_queue_settings', 'project_id', 'projects', 'estricta');

-- El puesto que le dio una persona dentro de su prioridad; NULL, sin ordenar a mano (va detrás, por antigüedad).
ALTER TABLE issue_queue ADD COLUMN manual_rank integer;

-- +goose Down
ALTER TABLE issue_queue DROP COLUMN manual_rank;
SELECT jighub_rls_quitar('issue_queue_settings');
DROP TABLE issue_queue_settings;
