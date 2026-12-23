-- +goose Up
-- Los archivos que no son imagen y una migración copia a la wiki van junto a sus imágenes (mismo cupo, moderación y
-- borrado). file_name es su nombre de descarga; NULL, una imagen.
-- jighub:compatible: columna nueva que admite NULL; la versión anterior no la lee ni la escribe.
ALTER TABLE wiki_images ADD COLUMN file_name text;

-- +goose Down
ALTER TABLE wiki_images DROP COLUMN file_name;
