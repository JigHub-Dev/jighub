-- Al traspasar un proyecto, las etiquetas de la organización de origen que nombra una regla por ruta, que ya se pusieron solas en
-- una propuesta o que absorbieron otra pasan a ser del proyecto, y lo que apuntaba a ellas pasa a apuntar a la copia: sin esto
-- la regla dejaba de encontrar la suya y lo que una persona quitó podía volver a ponerse.
-- jighub:compatible: solo actúa al traspasar y no cambia ninguna tabla.
-- +goose Up
-- +goose StatementBegin
CREATE FUNCTION jighub_etiquetas_por_ruta_al_traspasar() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    WITH nombradas AS (
        SELECT lower(btrim(substr(r.linea, strpos(r.linea, '=') + 1), ' ' || chr(9) || chr(13))) AS nombre
        FROM proposal_settings s CROSS JOIN LATERAL string_to_table(s.label_rules, chr(10)) AS r(linea)
        WHERE s.project_id = NEW.id AND strpos(r.linea, '=') > 0 AND left(ltrim(r.linea, ' ' || chr(9)), 1) <> '#'
    )
    INSERT INTO labels (org_id, project_id, name, color, description)
    SELECT NEW.org_id, NEW.id, l.name, l.color, l.description FROM labels l
    WHERE l.project_id IS NULL AND l.org_id = OLD.org_id AND (
        lower(l.name) IN (SELECT nombre FROM nombradas)
        OR EXISTS (SELECT 1 FROM proposal_auto_labels a WHERE a.project_id = NEW.id AND a.label_id = l.id)
        OR EXISTS (SELECT 1 FROM label_merges m WHERE m.project_id = NEW.id AND m.label_id = l.id))
    ON CONFLICT DO NOTHING;

    INSERT INTO proposal_auto_labels (project_id, number, label_id, at)
    SELECT a.project_id, a.number, nueva.id, a.at
    FROM proposal_auto_labels a
    JOIN labels vieja ON vieja.id = a.label_id AND vieja.project_id IS NULL AND vieja.org_id = OLD.org_id
    JOIN labels nueva ON nueva.project_id = NEW.id AND lower(nueva.name) = lower(vieja.name)
    WHERE a.project_id = NEW.id
    ON CONFLICT DO NOTHING;
    DELETE FROM proposal_auto_labels a USING labels vieja
    WHERE a.project_id = NEW.id AND vieja.id = a.label_id AND vieja.project_id IS NULL AND vieja.org_id = OLD.org_id;

    -- Los nombres de antes, que las reglas siguen encontrando.
    UPDATE label_merges m SET label_id = nueva.id FROM labels vieja, labels nueva
    WHERE m.project_id = NEW.id AND vieja.id = m.label_id AND vieja.project_id IS NULL AND vieja.org_id = OLD.org_id
      AND nueva.project_id = NEW.id AND lower(nueva.name) = lower(vieja.name);
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: sin reglas por ruta, etiquetas puestas solas ni fusionadas no hace nada.
CREATE TRIGGER jighub_etiquetas_por_ruta_al_traspasar AFTER UPDATE OF org_id ON projects
    FOR EACH ROW WHEN (OLD.org_id IS DISTINCT FROM NEW.org_id) EXECUTE FUNCTION jighub_etiquetas_por_ruta_al_traspasar();

-- +goose Down
DROP TRIGGER jighub_etiquetas_por_ruta_al_traspasar ON projects;
DROP FUNCTION jighub_etiquetas_por_ruta_al_traspasar();
