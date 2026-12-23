-- +goose Up
-- jighub:compatible: tabla nueva y vacía; sin filas no le llega nada a nadie.
-- Seguir las discusiones nuevas de una categoría o las que llevan una etiqueta (conv/discusiones_temas.go). Cada fila es de
-- una de las dos cosas. Sin columnas de texto.
CREATE TABLE discussion_follows (
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    category_id uuid REFERENCES discussion_categories (id) ON DELETE CASCADE,
    label_id    uuid REFERENCES labels (id) ON DELETE CASCADE,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT discussion_follows_one CHECK ((category_id IS NULL) <> (label_id IS NULL))
);
CREATE UNIQUE INDEX discussion_follows_category_key ON discussion_follows (category_id, user_id) WHERE category_id IS NOT NULL;
CREATE UNIQUE INDEX discussion_follows_label_key ON discussion_follows (label_id, project_id, user_id) WHERE label_id IS NOT NULL;
CREATE INDEX discussion_follows_project_idx ON discussion_follows (project_id, user_id);
CREATE INDEX discussion_follows_user_idx ON discussion_follows (user_id);
SELECT jighub_rls_aplicar('discussion_follows', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('discussion_follows');
DROP TABLE discussion_follows;
