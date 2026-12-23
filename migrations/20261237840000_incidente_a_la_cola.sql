-- +goose Up
-- El incidente del tronco como tarea de la cola (internal/issues/incidente.go). Solo se añade.
-- incident_issues: con qué issue se mandó cada incidente (una vez) y si ya se cerró al volver a verde. issue_number es 0 solo
-- dentro de la transacción que crea el issue.
CREATE TABLE incident_issues (
    project_id   uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    incident_id  bigint      NOT NULL,
    issue_number integer     NOT NULL,
    sent_at      timestamptz NOT NULL DEFAULT now(),
    closed_at    timestamptz,
    PRIMARY KEY (project_id, incident_id)
);
SELECT jighub_rls_aplicar('incident_issues', 'project_id', 'projects', 'estricta');

-- incident_queue_auto: apagado por omisión (sin fila). La persona en cuyo nombre se mandan solos.
CREATE TABLE incident_queue_auto (
    project_id uuid        PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    since      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX incident_queue_auto_user_idx ON incident_queue_auto (user_id);
SELECT jighub_rls_aplicar('incident_queue_auto', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('incident_queue_auto');
DROP TABLE incident_queue_auto;
SELECT jighub_rls_quitar('incident_issues');
DROP TABLE incident_issues;
