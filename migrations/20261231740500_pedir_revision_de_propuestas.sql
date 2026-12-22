-- +goose Up
-- A quién se le pidió revisar una propuesta. No bloquea nada ni guarda texto: la petición está pendiente mientras la propuesta
-- siga abierta y esa persona no haya comentado después de pedírsela. Solo una tabla nueva: la versión anterior no la conoce.
CREATE TABLE proposal_review_requests (
    project_id   uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    number       integer     NOT NULL,
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    requested_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, number, user_id),
    FOREIGN KEY (project_id, number) REFERENCES proposals (project_id, number) ON DELETE CASCADE
);
CREATE INDEX proposal_review_requests_user_idx ON proposal_review_requests (user_id);
SELECT jighub_rls_aplicar('proposal_review_requests', 'project_id', 'projects', 'estricta');

-- +goose Down
DROP TABLE proposal_review_requests;
