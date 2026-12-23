-- +goose Up
-- Páginas fijadas al principio del índice de la wiki (docs/diseno/WIKI.md). Una columna nueva que admite nulos: la versión
-- anterior no la mira.
ALTER TABLE wiki_pages ADD COLUMN pinned_at timestamptz;

-- +goose Down
ALTER TABLE wiki_pages DROP COLUMN pinned_at;
