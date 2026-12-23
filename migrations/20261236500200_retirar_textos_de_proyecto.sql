-- +goose Up
-- La administración de la instalación puede retirar la descripción, los temas y el sitio de un proyecto sin ocultarlo entero.
-- jighub:compatible: un destino más en las acciones de moderación; la versión anterior no lo escribe.
ALTER TABLE moderation_actions ADD COLUMN text_project_id uuid REFERENCES projects (id) ON DELETE CASCADE;
-- jighub:compatible: solo amplía los destinos admitidos
ALTER TABLE moderation_actions DROP CONSTRAINT moderation_actions_target;
-- jighub:compatible: solo amplía los destinos admitidos
ALTER TABLE moderation_actions ADD CONSTRAINT moderation_actions_target CHECK (num_nonnulls(project_id, user_id, organization_id, page_org_id, text_project_id) = 1) NOT VALID;
ALTER TABLE moderation_actions VALIDATE CONSTRAINT moderation_actions_target;
-- jighub:compatible: la versión anterior no escribe text_project_id, así que no choca con este índice
CREATE UNIQUE INDEX moderation_actions_text_project_idx ON moderation_actions (text_project_id) WHERE undone_at IS NULL;

-- Lo retirado no se vuelve a poner por ninguna vía mientras la acción siga vigente.
-- +goose StatementBegin
CREATE FUNCTION jighub_textos_de_proyecto_retirados() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM moderation_actions WHERE text_project_id = NEW.id AND undone_at IS NULL) THEN
        NEW.description := '';
        NEW.topics := '{}';
        NEW.homepage := '';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- jighub:compatible: solo pesa con una acción vigente
CREATE TRIGGER projects_textos_retirados BEFORE UPDATE ON projects FOR EACH ROW EXECUTE FUNCTION jighub_textos_de_proyecto_retirados();

-- +goose Down
DROP TRIGGER projects_textos_retirados ON projects;
DROP FUNCTION jighub_textos_de_proyecto_retirados();
DELETE FROM moderation_actions WHERE text_project_id IS NOT NULL;
DROP INDEX moderation_actions_text_project_idx;
ALTER TABLE moderation_actions DROP CONSTRAINT moderation_actions_target;
ALTER TABLE moderation_actions DROP COLUMN text_project_id;
ALTER TABLE moderation_actions ADD CONSTRAINT moderation_actions_target CHECK (num_nonnulls(project_id, user_id, organization_id, page_org_id) = 1);
