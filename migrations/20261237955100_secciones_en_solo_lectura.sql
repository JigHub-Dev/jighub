-- +goose Up
-- La wiki y las discusiones en solo lectura (docs/diseno/secciones-del-proyecto.md): se ven y no se escriben. Por omisión
-- no, así que nada cambia en los proyectos que ya existen.
ALTER TABLE projects
    ADD COLUMN wiki_read_only boolean NOT NULL DEFAULT false,
    ADD COLUMN discussions_read_only boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE projects DROP COLUMN discussions_read_only, DROP COLUMN wiki_read_only;
