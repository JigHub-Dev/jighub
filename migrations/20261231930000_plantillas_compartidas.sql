-- +goose Up
-- Plantillas de respuesta compartidas (docs/ISSUES.md, «Plantillas de respuesta»): textos que un proyecto o una organización ofrece a
-- quien comenta. Sin project_id son de la organización. El org_id lo escribe quien inserta (rls.Scoped y orgPropia en las pruebas); el
-- traspaso del proyecto se lleva las suyas con el disparador de abajo.
CREATE TABLE shared_replies (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    project_id uuid REFERENCES projects (id) ON DELETE CASCADE,
    title      text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 60),
    body       text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 4000),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX shared_replies_org_title_idx ON shared_replies (org_id, lower(title)) WHERE project_id IS NULL;
CREATE UNIQUE INDEX shared_replies_project_title_idx ON shared_replies (project_id, lower(title)) WHERE project_id IS NOT NULL;
SELECT jighub_rls_aplicar('shared_replies', NULL, NULL, 'estricta');

-- +goose StatementBegin
CREATE FUNCTION jighub_plantillas_al_traspasar() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    UPDATE shared_replies SET org_id = NEW.org_id WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER plantillas_al_traspasar AFTER UPDATE OF org_id ON projects
    FOR EACH ROW WHEN (OLD.org_id IS DISTINCT FROM NEW.org_id) EXECUTE FUNCTION jighub_plantillas_al_traspasar();

-- +goose Down
DROP TRIGGER plantillas_al_traspasar ON projects;
DROP FUNCTION jighub_plantillas_al_traspasar();
SELECT jighub_rls_quitar('shared_replies');
DROP TABLE shared_replies;
