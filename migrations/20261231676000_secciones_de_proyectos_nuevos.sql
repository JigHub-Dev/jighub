-- +goose Up
-- Secciones con las que nacen los proyectos nuevos de una organización (docs/diseno/ajustes-de-proyectos-nuevos.md). Se guarda
-- lo apagado, como en projects: sin fila o sin marcar, todo encendido, como hasta ahora.
-- jighub:compatible: columnas nuevas con valor por omisión; la versión anterior no las nombra y al guardar no las toca
ALTER TABLE org_new_project_settings
    ADD COLUMN issues_off      boolean NOT NULL DEFAULT false,
    ADD COLUMN wiki_off        boolean NOT NULL DEFAULT false,
    ADD COLUMN discussions_off boolean NOT NULL DEFAULT false;

-- En el mismo sitio que las etiquetas por omisión, un disparador sobre projects, para que valga en toda vía de alta. Este va
-- ANTES de insertar: cambia la propia fila, y lo que devuelve el alta ya dice cómo nació. Solo apaga, nunca enciende.
-- +goose StatementBegin
CREATE FUNCTION jighub_secciones_de_proyecto_nuevo() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    s record;
BEGIN
    SELECT issues_off, wiki_off, discussions_off INTO s FROM org_new_project_settings WHERE org_id = NEW.org_id;
    IF FOUND THEN
        NEW.issues_off := NEW.issues_off OR s.issues_off;
        NEW.wiki_off := NEW.wiki_off OR s.wiki_off;
        NEW.discussions_on := NEW.discussions_on AND NOT s.discussions_off;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- jighub:compatible: sin secciones marcadas no cambia la fila
CREATE TRIGGER jighub_secciones_de_proyecto_nuevo BEFORE INSERT ON projects
    FOR EACH ROW EXECUTE FUNCTION jighub_secciones_de_proyecto_nuevo();

-- +goose Down
DROP TRIGGER jighub_secciones_de_proyecto_nuevo ON projects;
DROP FUNCTION jighub_secciones_de_proyecto_nuevo();
ALTER TABLE org_new_project_settings DROP COLUMN discussions_off, DROP COLUMN wiki_off, DROP COLUMN issues_off;
