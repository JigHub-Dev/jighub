-- +goose Up
-- jighub:compatible: columna nueva con NULL; el binario anterior no la lee ni la escribe.
-- D102: lo último que jighub le dijo a jig de quién es cada proyecto («<emisor> org:org:<id>»), que decide qué runners lo prueban.
-- NULL o distinto de lo que toca hoy: queda pendiente y el repaso de la cola lo vuelve a decir.
ALTER TABLE projects ADD COLUMN jig_org text;

-- +goose Down
ALTER TABLE projects DROP COLUMN jig_org;
