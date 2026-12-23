-- +goose Up
-- Responsables de una propuesta, con la misma forma que los de un issue (issue_assignees): una persona o un agente, por nombre.
-- Solo una tabla nueva.
CREATE TABLE proposal_assignees (
    project_id  uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    number      integer     NOT NULL,
    name        text        NOT NULL,
    kind        text        NOT NULL CHECK (kind IN ('person', 'agent')),
    user_id     uuid        REFERENCES users (id) ON DELETE CASCADE,
    assigned_by text        NOT NULL,
    assigned_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, number, name),
    FOREIGN KEY (project_id, number) REFERENCES proposals (project_id, number) ON DELETE CASCADE
);
CREATE INDEX proposal_assignees_name_idx ON proposal_assignees (lower(name));
SELECT jighub_rls_aplicar('proposal_assignees', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('proposal_assignees');
DROP TABLE proposal_assignees;
