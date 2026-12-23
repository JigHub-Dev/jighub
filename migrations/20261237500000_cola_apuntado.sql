-- Un plan sin cola (el que manda un agente) deja apuntado lo que cada tarea pedirá cuando una persona la encole: lo que hay
-- que saber, las carpetas que toca, su talla y el nivel (docs/diseno/COLA-DE-AGENTES.md, «Lo que deja apuntado un plan»).
-- jighub:compatible: tabla nueva; el binario anterior no la nombra (y encola sin esos datos).
-- +goose Up
CREATE TABLE issue_queue_hints (
    issue_id   uuid     PRIMARY KEY REFERENCES issues (id) ON DELETE CASCADE,
    project_id uuid     NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    needs      text[]   NOT NULL DEFAULT '{}',
    folders    text[]   NOT NULL DEFAULT '{}',
    size       smallint NOT NULL DEFAULT 0,
    level      smallint NOT NULL DEFAULT 0
);
CREATE INDEX issue_queue_hints_project_idx ON issue_queue_hints (project_id);

SELECT jighub_rls_aplicar('issue_queue_hints', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('issue_queue_hints');
DROP TABLE issue_queue_hints;
