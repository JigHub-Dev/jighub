-- +goose Up
-- Cola de primera contribución retenida (/ayuda/comunidad): con la opción puesta, el issue o el comentario de quien
-- nunca ha participado en el proyecto espera aquí hasta que una persona que lo mantiene lo aprueba. No está en issues ni en
-- conv_comments, así que ninguna lectura lo ve, no cuenta, no avisa y no dispara nada. Al aprobarlo se crea por el camino de
-- siempre y esta fila se queda sin su texto; rechazado, se conserva.
-- jighub:compatible: tablas nuevas; la versión anterior no las lee ni las escribe.
CREATE TABLE first_contribution_holds (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    enabled_by uuid REFERENCES users (id) ON DELETE SET NULL,
    enabled_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('first_contribution_holds', 'project_id', 'projects', 'estricta');

CREATE TABLE held_contributions (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    author_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    kind         text NOT NULL DEFAULT 'comment' CHECK (kind IN ('issue', 'comment')),
    subject_kind text NOT NULL DEFAULT '', -- solo de un comentario
    subject_key  text NOT NULL DEFAULT '',
    title        text NOT NULL DEFAULT '', -- solo de un issue
    body         text NOT NULL DEFAULT '',
    extra        jsonb NOT NULL DEFAULT '{}', -- hilo y línea del comentario, o etiquetas y campos del issue
    state        text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'approved', 'rejected')),
    decided_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    decided_at   timestamptz,
    note         text NOT NULL DEFAULT '', -- por qué se rechazó: lo lee su autor
    result       text NOT NULL DEFAULT '', -- número del issue o id del comentario creado al aprobar
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX held_contributions_queue_idx ON held_contributions (project_id, state, created_at);
CREATE INDEX held_contributions_author_idx ON held_contributions (author_id);
SELECT jighub_rls_aplicar('held_contributions', 'project_id', 'projects', 'estricta');

-- +goose Down
DROP TABLE held_contributions;
DROP TABLE first_contribution_holds;
