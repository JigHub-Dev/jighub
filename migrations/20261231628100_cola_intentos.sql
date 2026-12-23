-- Repetir una tarea fallida con lo aprendido (docs/diseno/COLA-DE-AGENTES.md): qué intentó quien tuvo un issue de la cola y por
-- qué no salió. Los intentos son del issue: sobreviven a sacarlo de la cola y volver a ponerlo, y se borran con él.
-- jighub:compatible: columna nueva con valor por omisión y tabla nueva; el binario anterior no las nombra.
-- +goose Up
ALTER TABLE issue_queue ADD COLUMN tries smallint NOT NULL DEFAULT 0 CHECK (tries >= 0); -- sin éxito desde que se puso

CREATE TABLE issue_queue_attempts (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    issue_id   uuid NOT NULL REFERENCES issues (id) ON DELETE CASCADE,
    agent      text NOT NULL,                                          -- el nombre con que lo tenía
    written_by uuid REFERENCES users (id) ON DELETE SET NULL,          -- la cuenta que escribió la nota; NULL: nadie (caducó)
    outcome    text NOT NULL CHECK (outcome IN ('soltado', 'retirado', 'caducado', 'revertido')),
    tried      text NOT NULL DEFAULT '' CHECK (char_length(tried) <= 500),
    why        text NOT NULL DEFAULT '' CHECK (char_length(why) <= 200),
    hidden     boolean NOT NULL DEFAULT false,                         -- se quitó texto oculto
    taken_at   timestamptz,
    ended_at   timestamptz NOT NULL
);
CREATE INDEX issue_queue_attempts_issue ON issue_queue_attempts (issue_id, id);
SELECT jighub_rls_aplicar('issue_queue_attempts', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('issue_queue_attempts');
DROP TABLE issue_queue_attempts;
ALTER TABLE issue_queue DROP COLUMN tries;
