-- +goose Up
-- Lo anotado como eliminado que una restauración trajo de vuelta y no se ha borrado queda apartado con una marca, que se
-- recalcula en cada arranque desde la lista (internal/web/cuarentena.go). No borra ni reescribe nada.
-- jighub:compatible: columnas nuevas que admiten NULL y la versión anterior no lee ni escribe.
ALTER TABLE users ADD COLUMN quarantined_at timestamptz;
ALTER TABLE projects ADD COLUMN quarantined_at timestamptz;
ALTER TABLE issue_images ADD COLUMN quarantined_at timestamptz;
ALTER TABLE snippets ADD COLUMN quarantined_at timestamptz;
ALTER TABLE wiki_images ADD COLUMN quarantined_at timestamptz;

-- +goose Down
ALTER TABLE wiki_images DROP COLUMN quarantined_at;
ALTER TABLE snippets DROP COLUMN quarantined_at;
ALTER TABLE issue_images DROP COLUMN quarantined_at;
ALTER TABLE projects DROP COLUMN quarantined_at;
ALTER TABLE users DROP COLUMN quarantined_at;
