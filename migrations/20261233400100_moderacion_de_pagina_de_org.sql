-- +goose Up
-- jighub:compatible: un destino más en las acciones de moderación, sin escribir por la versión anterior.
-- La administración de la instalación puede retirar la imagen y la descripción de una organización. Columna aparte de
-- organization_id (el diseño propio): cada cosa se retira y se deshace por separado.
ALTER TABLE moderation_actions ADD COLUMN page_org_id uuid REFERENCES organizations (id) ON DELETE CASCADE;
-- jighub:compatible: solo amplía los destinos admitidos
ALTER TABLE moderation_actions DROP CONSTRAINT moderation_actions_target;
-- jighub:compatible: solo amplía los destinos admitidos
ALTER TABLE moderation_actions ADD CONSTRAINT moderation_actions_target CHECK (num_nonnulls(project_id, user_id, organization_id, page_org_id) = 1) NOT VALID;
ALTER TABLE moderation_actions VALIDATE CONSTRAINT moderation_actions_target;
-- jighub:compatible: la versión anterior no escribe page_org_id, así que no choca con este índice
CREATE UNIQUE INDEX moderation_actions_page_org_idx ON moderation_actions (page_org_id) WHERE undone_at IS NULL;

-- Lo retirado no se vuelve a poner por ninguna vía (web, API, jh) mientras la acción siga vigente.
-- +goose StatementBegin
CREATE FUNCTION jighub_pagina_org_retirada(o uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT EXISTS (SELECT 1 FROM moderation_actions WHERE page_org_id = o AND undone_at IS NULL)
$$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION jighub_pagina_org_descripcion() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF jighub_pagina_org_retirada(NEW.id) THEN
        NEW.description := '';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER organizations_pagina_retirada BEFORE UPDATE ON organizations FOR EACH ROW EXECUTE FUNCTION jighub_pagina_org_descripcion();
-- +goose StatementBegin
CREATE FUNCTION jighub_pagina_org_imagen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF jighub_pagina_org_retirada(NEW.org_id) THEN
        RETURN NULL;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER org_images_pagina_retirada BEFORE INSERT ON org_images FOR EACH ROW EXECUTE FUNCTION jighub_pagina_org_imagen();

-- +goose Down
DROP TRIGGER org_images_pagina_retirada ON org_images;
DROP FUNCTION jighub_pagina_org_imagen();
DROP TRIGGER organizations_pagina_retirada ON organizations;
DROP FUNCTION jighub_pagina_org_descripcion();
DROP FUNCTION jighub_pagina_org_retirada(uuid);
DELETE FROM moderation_actions WHERE page_org_id IS NOT NULL;
DROP INDEX moderation_actions_page_org_idx;
ALTER TABLE moderation_actions DROP CONSTRAINT moderation_actions_target;
ALTER TABLE moderation_actions DROP COLUMN page_org_id;
ALTER TABLE moderation_actions ADD CONSTRAINT moderation_actions_target CHECK (num_nonnulls(project_id, user_id, organization_id) = 1);
