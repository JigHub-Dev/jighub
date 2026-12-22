-- +goose Up
-- D40: FirstLaneLand pide el primer cambio de un carril (nombre de agente antes de la barra) en un proyecto. Sin este índice
-- recorre todos los cambios del proyecto por cada agente distinto de la página.
-- jighub:compatible: solo añade un índice; la tabla aún es pequeña
CREATE INDEX IF NOT EXISTS trunk_index_carril ON trunk_index (project_id, (lower(split_part(agent, '/', 1))), landed_at);

-- +goose Down
DROP INDEX IF EXISTS trunk_index_carril;
