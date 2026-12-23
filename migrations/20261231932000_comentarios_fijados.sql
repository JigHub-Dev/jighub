-- +goose Up
-- El comentario fijado arriba de una conversación: uno por issue, propuesta o discusión (docs/ISSUES.md).
CREATE TABLE conversation_pins (
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    subject_kind text NOT NULL,
    subject_key  text NOT NULL,
    comment_id   uuid NOT NULL REFERENCES conv_comments (id) ON DELETE CASCADE,
    pinned_by    uuid NOT NULL, -- sin clave ajena: el nombre se lee de la cuenta
    created_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, subject_kind, subject_key)
);
SELECT jighub_rls_aplicar('conversation_pins', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('conversation_pins');
DROP TABLE conversation_pins;
