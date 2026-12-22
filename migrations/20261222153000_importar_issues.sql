-- +goose Up
-- Importar issues de otro sistema (hoy GitHub). Reimportar no duplica: cada issue y cada comentario de origen
-- se anota con el número o el id que tenía allí. El token de GitHub no se guarda en ninguna parte.

-- Un issue de origen (`github.com/dueño/repo` + su número) y el issue que le corresponde en el proyecto.
CREATE TABLE issue_imports (
    project_id        uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    source            text NOT NULL CHECK (char_length(source) BETWEEN 3 AND 200),
    source_number     integer NOT NULL CHECK (source_number > 0),
    issue_number      integer NOT NULL,
    -- Cuándo cambió por última vez en el origen: si no cambió, reimportar lo salta sin pedir sus comentarios.
    source_updated_at timestamptz NOT NULL,
    imported_at       timestamptz NOT NULL DEFAULT now(),
    imported_by       text NOT NULL,
    PRIMARY KEY (project_id, source, source_number),
    CONSTRAINT issue_imports_issue_fk FOREIGN KEY (project_id, issue_number) REFERENCES issues (project_id, number) ON DELETE CASCADE
);
CREATE INDEX issue_imports_issue_idx ON issue_imports (project_id, issue_number);

-- Un comentario de origen (su id allí) y el comentario que le corresponde en la conversación del issue.
CREATE TABLE issue_import_comments (
    project_id        uuid NOT NULL,
    source            text NOT NULL,
    source_number     integer NOT NULL,
    source_comment_id bigint NOT NULL,
    comment_id        uuid NOT NULL REFERENCES conv_comments (id) ON DELETE CASCADE,
    PRIMARY KEY (project_id, source, source_comment_id),
    CONSTRAINT issue_import_comments_issue_fk FOREIGN KEY (project_id, source, source_number) REFERENCES issue_imports (project_id, source, source_number) ON DELETE CASCADE
);
CREATE INDEX issue_import_comments_issue_idx ON issue_import_comments (project_id, source, source_number);

-- +goose Down
DROP TABLE issue_import_comments;
DROP TABLE issue_imports;
