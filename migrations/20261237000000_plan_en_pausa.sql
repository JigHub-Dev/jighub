-- Pausar un plan (docs/diseno/COLA-DE-AGENTES.md, «Pausar un plan»): ni el issue ni lo que cuelga de él se reparte, y lo ya
-- tomado se termina. El resto de la cola sigue.
-- jighub:compatible: tabla nueva; el binario anterior no la nombra (y reparte como si no hubiera pausa).
-- +goose Up
CREATE TABLE issue_plan_pauses (
    issue_id   uuid        PRIMARY KEY REFERENCES issues (id) ON DELETE CASCADE,
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    paused_at  timestamptz NOT NULL,
    paused_by  uuid        REFERENCES users (id) ON DELETE SET NULL,
    reason     text        NOT NULL DEFAULT ''
);
CREATE INDEX issue_plan_pauses_project_idx ON issue_plan_pauses (project_id);
CREATE INDEX issue_plan_pauses_by_idx ON issue_plan_pauses (paused_by) WHERE paused_by IS NOT NULL;

SELECT jighub_rls_aplicar('issue_plan_pauses', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('issue_plan_pauses');
DROP TABLE issue_plan_pauses;
