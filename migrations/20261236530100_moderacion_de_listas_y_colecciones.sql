-- +goose Up
-- Las listas de proyectos y las colecciones se pueden reportar, y la administración de la instalación puede retirar su
-- nombre y su descripción.
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE reports DROP CONSTRAINT reports_target_kind_check;
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE reports ADD CONSTRAINT reports_target_kind_check CHECK (target_kind IN ('user', 'project', 'discussion', 'comment', 'issue', 'proposal', 'org', 'app', 'attachment', 'url', 'snippet', 'snippet-comment', 'package', 'list', 'collection')) NOT VALID;
ALTER TABLE reports VALIDATE CONSTRAINT reports_target_kind_check;

-- jighub:compatible: dos destinos más en las acciones de moderación; la versión anterior no los escribe.
ALTER TABLE moderation_actions ADD COLUMN list_id uuid REFERENCES project_lists (id) ON DELETE CASCADE;
-- jighub:compatible: dos destinos más en las acciones de moderación; la versión anterior no los escribe.
ALTER TABLE moderation_actions ADD COLUMN collection_id uuid REFERENCES collections (id) ON DELETE CASCADE;
-- jighub:compatible: solo amplía los destinos admitidos
ALTER TABLE moderation_actions DROP CONSTRAINT moderation_actions_target;
-- jighub:compatible: solo amplía los destinos admitidos
ALTER TABLE moderation_actions ADD CONSTRAINT moderation_actions_target CHECK (num_nonnulls(project_id, user_id, organization_id, page_org_id, text_project_id, list_id, collection_id) = 1) NOT VALID;
ALTER TABLE moderation_actions VALIDATE CONSTRAINT moderation_actions_target;
-- jighub:compatible: la versión anterior no escribe list_id, así que no choca con este índice
CREATE UNIQUE INDEX moderation_actions_list_idx ON moderation_actions (list_id) WHERE undone_at IS NULL;
-- jighub:compatible: la versión anterior no escribe collection_id, así que no choca con este índice
CREATE UNIQUE INDEX moderation_actions_collection_idx ON moderation_actions (collection_id) WHERE undone_at IS NULL;

-- Lo retirado no se vuelve a poner por ninguna vía mientras la acción siga vigente.
-- +goose StatementBegin
CREATE FUNCTION jighub_lista_retirada() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM moderation_actions WHERE list_id = NEW.id AND undone_at IS NULL) THEN
        NEW.name := 'Lista retirada';
        NEW.description := '';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- jighub:compatible: solo pesa con una acción vigente
CREATE TRIGGER project_lists_retirada BEFORE UPDATE ON project_lists FOR EACH ROW EXECUTE FUNCTION jighub_lista_retirada();
-- +goose StatementBegin
CREATE FUNCTION jighub_coleccion_retirada() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM moderation_actions WHERE collection_id = NEW.id AND undone_at IS NULL) THEN
        NEW.title := 'Colección retirada';
        NEW.description := '';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- jighub:compatible: solo pesa con una acción vigente
CREATE TRIGGER collections_retirada BEFORE UPDATE ON collections FOR EACH ROW EXECUTE FUNCTION jighub_coleccion_retirada();

-- +goose Down
DROP TRIGGER collections_retirada ON collections;
DROP FUNCTION jighub_coleccion_retirada();
DROP TRIGGER project_lists_retirada ON project_lists;
DROP FUNCTION jighub_lista_retirada();
DELETE FROM moderation_actions WHERE list_id IS NOT NULL OR collection_id IS NOT NULL;
DROP INDEX moderation_actions_collection_idx;
DROP INDEX moderation_actions_list_idx;
ALTER TABLE moderation_actions DROP CONSTRAINT moderation_actions_target;
ALTER TABLE moderation_actions DROP COLUMN collection_id;
ALTER TABLE moderation_actions DROP COLUMN list_id;
ALTER TABLE moderation_actions ADD CONSTRAINT moderation_actions_target CHECK (num_nonnulls(project_id, user_id, organization_id, page_org_id, text_project_id) = 1);
DELETE FROM reports WHERE target_kind IN ('list', 'collection');
ALTER TABLE reports DROP CONSTRAINT reports_target_kind_check;
ALTER TABLE reports ADD CONSTRAINT reports_target_kind_check CHECK (target_kind IN ('user', 'project', 'discussion', 'comment', 'issue', 'proposal', 'org', 'app', 'attachment', 'url', 'snippet', 'snippet-comment', 'package'));
