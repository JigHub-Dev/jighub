-- Retirar una sugerencia de la wiki borra también su título (internal/wiki/sugerencias.go); las que se retiraron antes lo
-- conservaban. Solo las retiradas y solo el título.
-- jighub:compatible: la columna sigue NOT NULL y queda con la cadena vacía, que la versión anterior lee igual.

-- +goose Up
SELECT set_config('jighub.bypass', 'on', true);
UPDATE wiki_suggestions SET title = '' WHERE state = 'retirada' AND title <> '';
SELECT set_config('jighub.bypass', 'off', true);

-- +goose Down
-- No se deshace: el texto retirado no se guarda en ninguna otra parte.
SELECT 1;
