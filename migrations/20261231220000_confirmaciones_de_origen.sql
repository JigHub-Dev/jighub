-- +goose Up
-- Qué @N es cada confirmación del repositorio de origen de un proyecto importado con historia. jig aplana las fusiones y su espejo git
-- cambia los SHA desde la primera, así que solo el clon de la importación sabe esta correspondencia: se guarda antes de borrarlo
-- (docs/PETICIONES-A-JIG.md, M1). `exact`: el árbol de la confirmación es el de ese @N; si no, es de una rama que llegó en él.
CREATE TABLE source_commits (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    sha        text NOT NULL,
    tx         bigint NOT NULL CHECK (tx > 0),
    exact      boolean NOT NULL,
    PRIMARY KEY (project_id, sha)
);
SELECT jighub_rls_aplicar('source_commits', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('source_commits');
DROP TABLE source_commits;
