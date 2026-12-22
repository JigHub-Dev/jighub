-- Una fila por ruta que ha existido, con su último cambio: buscar archivos por nombre leía todas las rutas de path_touch (toda la
-- historia) y las cargaba de nuevo en memoria tras cada land. La mantiene un disparador de path_touch, así que sigue al día también
-- mientras la versión anterior siga indexando. Todo se puede borrar y rehacer desde path_touch.
-- +goose Up
SELECT set_config('jighub.bypass', 'on', true);

CREATE TABLE path_current (
    project_id uuid    NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    path       text    NOT NULL,
    name_lower text    NOT NULL, -- el nombre sin carpeta, en minúsculas
    tx         bigint  NOT NULL, -- el último @N que la tocó
    live       boolean NOT NULL, -- false: borrada (se guarda para que rehacer un @N anterior no la resucite)
    PRIMARY KEY (project_id, path)
);
CREATE INDEX path_current_name ON path_current (project_id, name_lower text_pattern_ops) WHERE live;

SELECT jighub_rls_aplicar('path_current', 'project_id', 'projects', 'estricta');

-- Corre con el rol y el contexto de quien escribe path_touch: la seguridad por filas vale igual aquí. Gana siempre el @N más
-- nuevo, así que repetir un @N o indexarlos en desorden deja lo mismo.
-- +goose StatementBegin
CREATE FUNCTION jighub_path_current() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    INSERT INTO path_current (project_id, path, name_lower, tx, live)
    SELECT DISTINCT ON (n.project_id, n.path) n.project_id, n.path, lower(regexp_replace(n.path, '^.*/', '')), n.tx, n.op <> 'delete'
    FROM nuevas n
    ORDER BY n.project_id, n.path, n.tx DESC
    ON CONFLICT (project_id, path) DO UPDATE SET tx = EXCLUDED.tx, live = EXCLUDED.live WHERE path_current.tx <= EXCLUDED.tx;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: la versión anterior escribe path_touch igual; el disparador solo mantiene una tabla que ella no conoce.
CREATE TRIGGER path_current_al_dia AFTER INSERT ON path_touch
    REFERENCING NEW TABLE AS nuevas FOR EACH STATEMENT EXECUTE FUNCTION jighub_path_current();

-- El disparador ya bloquea las escrituras de path_touch hasta el final de la migración. Solo se copia lo que el índice da por
-- hecho (hasta touch_tip): al desligar un proyecto se borra su estado pero no path_touch, y esas rutas son de otro proyecto de jig.
INSERT INTO path_current (project_id, path, name_lower, tx, live)
SELECT DISTINCT ON (t.project_id, t.path) t.project_id, t.path, lower(regexp_replace(t.path, '^.*/', '')), t.tx, t.op <> 'delete'
FROM path_touch t
JOIN trunk_index_state s ON s.project_id = t.project_id AND t.tx <= s.touch_tip
ORDER BY t.project_id, t.path, t.tx DESC;

-- +goose Down
DROP TRIGGER path_current_al_dia ON path_touch;
DROP FUNCTION jighub_path_current();
SELECT jighub_rls_quitar('path_current');
DROP TABLE path_current;
