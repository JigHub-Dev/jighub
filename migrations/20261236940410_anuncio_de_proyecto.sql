-- +goose Up
-- jighub:compatible: tabla nueva y vacía; sin filas no sale ningún anuncio.
-- Anuncio de un proyecto (community/anuncio_de_proyecto.go): una línea con fecha de fin que sale arriba de sus páginas a
-- quien puede leerlo. Hay uno por proyecto como mucho.
CREATE TABLE project_announcements (
    project_id uuid        PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    id         uuid        NOT NULL DEFAULT gen_random_uuid(),
    body       text        NOT NULL CHECK (body <> '' AND char_length(body) <= 300),
    starts_at  timestamptz NOT NULL,
    ends_at    timestamptz NOT NULL,
    CHECK (ends_at > starts_at)
);
SELECT jighub_rls_aplicar('project_announcements', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('project_announcements');
DROP TABLE project_announcements;
