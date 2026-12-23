-- +goose Up
-- De qué origen se trajo una versión de la wiki (wiki.Import). Mientras la vigente la lleve, nadie ha tocado la página y
-- volver a traer puede completarla (imágenes sin copiar, `#N`); cualquier cambio es otra versión, sin la marca.
ALTER TABLE wiki_revisions ADD COLUMN imported_from text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE wiki_revisions DROP COLUMN imported_from;
