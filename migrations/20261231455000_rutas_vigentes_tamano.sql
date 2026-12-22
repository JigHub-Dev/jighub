-- El tamaño de cada archivo vigente, junto a su ruta: los lenguajes, la licencia y los archivos de comunidad leían toda la
-- historia de path_touch para quedarse con la última versión de cada ruta. Lo sigue manteniendo el mismo disparador.
-- +goose Up
SELECT set_config('jighub.bypass', 'on', true);

-- jighub:compatible: columna con valor por defecto; la versión anterior no la nombra y el disparador la rellena.
ALTER TABLE path_current ADD COLUMN size bigint NOT NULL DEFAULT 0;

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_path_current() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO path_current (project_id, path, name_lower, tx, live, size)
    SELECT DISTINCT ON (n.project_id, n.path) n.project_id, n.path, lower(regexp_replace(n.path, '^.*/', '')), n.tx, n.op <> 'delete', n.size
    FROM nuevas n
    ORDER BY n.project_id, n.path, n.tx DESC
    ON CONFLICT (project_id, path) DO UPDATE SET tx = EXCLUDED.tx, live = EXCLUDED.live, size = EXCLUDED.size WHERE path_current.tx <= EXCLUDED.tx;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- El ALTER bloquea path_current hasta el final: ningún disparador escribe entre la función nueva y este relleno.
UPDATE path_current c SET size = t.size
FROM path_touch t
WHERE t.project_id = c.project_id AND t.path = c.path AND t.tx = c.tx AND t.size <> 0;

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_path_current() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO path_current (project_id, path, name_lower, tx, live)
    SELECT DISTINCT ON (n.project_id, n.path) n.project_id, n.path, lower(regexp_replace(n.path, '^.*/', '')), n.tx, n.op <> 'delete'
    FROM nuevas n
    ORDER BY n.project_id, n.path, n.tx DESC
    ON CONFLICT (project_id, path) DO UPDATE SET tx = EXCLUDED.tx, live = EXCLUDED.live WHERE path_current.tx <= EXCLUDED.tx;
    RETURN NULL;
END $$;
-- +goose StatementEnd
ALTER TABLE path_current DROP COLUMN size;
