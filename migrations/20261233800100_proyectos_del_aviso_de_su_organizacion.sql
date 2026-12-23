-- +goose Up
-- El alcance guardado con el aviso de un filtro lleva proyectos (20261233800000): la base comprueba que sean de la organización
-- del aviso, como en el resto de tablas con organización. Un token que alcanza proyectos de varias guarda en cada aviso solo los
-- de la suya (internal/issues). Las filas que ya estuvieran cruzadas no se tocan: las cuenta jighub_proyecto_descuadres.
-- code_searches no lleva esto: es de la persona, sin organización.

-- Al traspasar el proyecto, el alcance se queda en los proyectos de la organización nueva. Si no queda ninguno, en el del aviso:
-- vacío querría decir «todos», y además sigue mandando lo que alcance el token hoy. Va entre a_org_id_al_cambiar, que pone la
-- organización nueva, y a_org_proyecto, que la comprueba: los disparadores corren por orden de nombre.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_aviso_de_filtro_al_traspasar() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    NEW.token_projects := ARRAY(SELECT p.id FROM projects p WHERE p.id = ANY (NEW.token_projects) AND p.org_id = NEW.org_id ORDER BY p.id);
    IF cardinality(NEW.token_projects) = 0 THEN
        NEW.token_projects := ARRAY[NEW.project_id];
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- jighub:compatible: solo cambia el alcance guardado al pasar el aviso a otra organización; el binario anterior no lo lee.
CREATE TRIGGER a_org_podar_alcance BEFORE UPDATE OF org_id ON issue_filter_alerts FOR EACH ROW
    WHEN (OLD.org_id IS DISTINCT FROM NEW.org_id AND NEW.token_projects IS NOT NULL)
    EXECUTE FUNCTION jighub_aviso_de_filtro_al_traspasar();

-- El proyecto de la lista que se traspasó después se conserva como historia, igual que en app_installations: no da acceso.
-- jighub:compatible: el binario anterior no escribe la columna; solo se rechaza lo cruzado.
SELECT jighub_proyecto_propio('issue_filter_alerts', 'token_projects',
    'NOT EXISTS (SELECT 1 FROM project_redirects r WHERE r.org_id = h.org_id AND r.project_id = p.id)');

-- +goose Down
DROP TRIGGER a_org_proyecto ON issue_filter_alerts;
DROP TRIGGER a_org_podar_alcance ON issue_filter_alerts;
DROP FUNCTION jighub_aviso_de_filtro_al_traspasar();
