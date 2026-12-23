-- +goose Up
-- Archivos que una persona (o un agente con su cuenta) marcó como vistos al revisar una propuesta. Se guarda la huella del
-- contenido que vio: si una versión nueva cambia el archivo, deja de estar visto sin que nadie haga nada. Es personal.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
CREATE TABLE proposal_file_views (
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    project_id uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    number     integer     NOT NULL,
    path       text        NOT NULL CHECK (path <> '' AND char_length(path) <= 4096),
    file_hash  text        NOT NULL CHECK (file_hash ~ '^[0-9a-f]{32}$'),
    seen_at    timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, project_id, number, path),
    FOREIGN KEY (project_id, number) REFERENCES proposals (project_id, number) ON DELETE CASCADE
);
CREATE INDEX proposal_file_views_project_idx ON proposal_file_views (project_id, number);
SELECT jighub_rls_aplicar('proposal_file_views', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('proposal_file_views');
DROP TABLE proposal_file_views;
