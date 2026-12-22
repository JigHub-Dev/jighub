-- +goose Up
-- Imágenes pegadas en issues (docs/diseno/IMAGENES-EN-ISSUES.md). data son los bytes ya recodificados (PNG o JPEG, sin
-- metadatos). comment_id es el comentario o la descripción que la publicó; sin él es una subida que todavía no usa nadie:
-- solo la ve quien la subió y el barrido la borra al día. uploader_id es quien la subió: a su espacio se le cuenta.
CREATE TABLE issue_images (
    id          uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id  uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    comment_id  uuid        REFERENCES conv_comments (id) ON DELETE CASCADE,
    uploader_id uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    mime        text        NOT NULL CHECK (mime IN ('image/png', 'image/jpeg')),
    data        bytea       NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX issue_images_comment_idx ON issue_images (comment_id) WHERE comment_id IS NOT NULL;
CREATE INDEX issue_images_uploader_idx ON issue_images (uploader_id, created_at);
CREATE INDEX issue_images_project_idx ON issue_images (project_id);
CREATE INDEX issue_images_loose_idx ON issue_images (created_at) WHERE comment_id IS NULL;

SELECT jighub_rls_aplicar('issue_images', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('issue_images');
DROP TABLE issue_images;
