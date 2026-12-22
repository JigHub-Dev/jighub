-- +goose Up
-- jighub:compatible: tabla nueva y vacía; sin filas, el disparador de projects no borra nada.
-- Discusiones de la organización (docs/COMUNIDAD-WEB.md): no son otras discusiones, salen de un proyecto de la organización
-- que elige un dueño. Solo se guarda la elección; los permisos y la moderación son los del proyecto.
CREATE TABLE org_discussions (
    org_id     uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX org_discussions_project_idx ON org_discussions (project_id);
SELECT jighub_rls_aplicar('org_discussions', NULL, NULL, 'estricta');

-- Un proyecto que cambia de organización o se archiva deja de ser el de origen, por cualquier camino que escriba la fila.
-- El borrado lo hace la clave foránea.
-- +goose StatementBegin
CREATE FUNCTION jighub_discusiones_de_org_suelta() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    IF NEW.org_id IS DISTINCT FROM OLD.org_id OR (NEW.archived_at IS NOT NULL AND OLD.archived_at IS NULL) THEN
        DELETE FROM org_discussions WHERE project_id = NEW.id;
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: sin filas en org_discussions no cambia nada de lo que escribe la versión anterior
CREATE TRIGGER jighub_discusiones_de_org_suelta AFTER UPDATE OF org_id, archived_at ON projects
    FOR EACH ROW EXECUTE FUNCTION jighub_discusiones_de_org_suelta();

-- +goose Down
DROP TRIGGER jighub_discusiones_de_org_suelta ON projects;
DROP FUNCTION jighub_discusiones_de_org_suelta();
SELECT jighub_rls_quitar('org_discussions');
DROP TABLE org_discussions;
