-- Lo que la cuarentena aparta de un texto eliminado que volvió con un respaldo: la columna se vacía en su sitio y lo que
-- había espera aquí, de donde vuelve si deja de estar pendiente (internal/web/cuarentena_texto.go). No borra nada al migrar.

-- +goose Up
-- jighub:compatible: tabla nueva; la versión anterior no la lee ni la escribe.
CREATE TABLE quarantine_stash (
    id         bigserial PRIMARY KEY,
    project_id uuid REFERENCES projects (id) ON DELETE CASCADE, -- nulo: un fragmento
    comment_id uuid, -- el comentario del que es copia; nulo: un fragmento
    line       text NOT NULL, -- la de la lista de lo eliminado
    tbl        text NOT NULL,
    col        text NOT NULL,
    row_id     text NOT NULL,
    original   text,
    blank      text -- lo que quedó en su sitio
);
CREATE INDEX quarantine_stash_line_idx ON quarantine_stash (line);
CREATE INDEX quarantine_stash_comment_idx ON quarantine_stash (comment_id);
CREATE INDEX quarantine_stash_project_idx ON quarantine_stash (project_id);
SELECT jighub_rls_aplicar('quarantine_stash', 'project_id', 'projects', 'anulable');

-- +goose Down
DROP TABLE quarantine_stash;
