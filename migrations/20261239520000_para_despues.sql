-- +goose Up
-- jighub:compatible: tabla nueva y vacía; una versión anterior no la lee ni la escribe.
-- «Para después» (conv/para_despues.go): discusiones y páginas de la wiki que una cuenta aparta para leerlas luego. Es de quien
-- las guarda. Cada fila es de una de las dos cosas. Sin columnas de texto.
CREATE TABLE saved_later (
    project_id    uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    discussion_id uuid REFERENCES discussions (id) ON DELETE CASCADE,
    page_id       uuid REFERENCES wiki_pages (id) ON DELETE CASCADE,
    created_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT saved_later_one CHECK ((discussion_id IS NULL) <> (page_id IS NULL))
);
CREATE UNIQUE INDEX saved_later_discussion_key ON saved_later (discussion_id, user_id) WHERE discussion_id IS NOT NULL;
CREATE UNIQUE INDEX saved_later_page_key ON saved_later (page_id, user_id) WHERE page_id IS NOT NULL;
CREATE INDEX saved_later_project_idx ON saved_later (project_id, user_id);
CREATE INDEX saved_later_user_idx ON saved_later (user_id, created_at DESC);
SELECT jighub_rls_aplicar('saved_later', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('saved_later');
DROP TABLE saved_later;
