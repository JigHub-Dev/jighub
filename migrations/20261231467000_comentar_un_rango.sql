-- +goose Up
-- Un comentario por línea puede abarcar un rango: anchor_line sigue siendo la última línea (bajo ella cuelga el hilo) y
-- anchor_start la primera; nulo, una sola línea. El orden y el máximo de líneas los comprueba internal/conv.
ALTER TABLE conv_comments ADD COLUMN anchor_start integer;

-- +goose Down
ALTER TABLE conv_comments DROP COLUMN anchor_start;
