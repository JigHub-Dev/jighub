-- +goose Up
-- jighub:compatible: dos tablas nuevas vacías y un destino más en las acciones de moderación; la versión anterior no lo escribe.
-- El diseño propio de la página de una organización (internal/web/diseno_org.go): lo mismo que profile_designs y sus imágenes,
-- pero son datos de la organización y van aislados por ella.
CREATE TABLE org_designs (
    org_id     uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    draft      jsonb NOT NULL CHECK (octet_length(draft::text) <= 2097152),
    published  jsonb CHECK (octet_length(published::text) <= 2097152),
    previous   jsonb CHECK (octet_length(previous::text) <= 2097152),
    updated_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('org_designs', NULL, NULL, 'estricta');

CREATE TABLE org_design_images (
    org_id       uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    hash         text NOT NULL,
    src          text NOT NULL,
    content_type text NOT NULL CHECK (content_type IN ('image/png', 'image/jpeg')),
    data         bytea NOT NULL CHECK (octet_length(data) <= 1048576),
    public       boolean NOT NULL DEFAULT false, -- las del diseño publicado; las demás solo las ven los dueños
    PRIMARY KEY (org_id, hash)
);
SELECT jighub_rls_aplicar('org_design_images', NULL, NULL, 'estricta');

-- La administración de la instalación también puede vaciar el diseño de una organización. La columna no se llama org_id porque
-- moderation_actions es de la instalación y no se aísla por organización.
ALTER TABLE moderation_actions ADD COLUMN organization_id uuid REFERENCES organizations (id) ON DELETE CASCADE;
-- jighub:compatible: solo amplía los destinos admitidos
ALTER TABLE moderation_actions DROP CONSTRAINT moderation_actions_target;
-- jighub:compatible: solo amplía los destinos admitidos
ALTER TABLE moderation_actions ADD CONSTRAINT moderation_actions_target CHECK (num_nonnulls(project_id, user_id, organization_id) = 1) NOT VALID;
ALTER TABLE moderation_actions VALIDATE CONSTRAINT moderation_actions_target;
-- jighub:compatible: la versión anterior no escribe organization_id, así que no choca con este índice
CREATE UNIQUE INDEX moderation_actions_org_idx ON moderation_actions (organization_id) WHERE undone_at IS NULL;

-- Un diseño vaciado no se vuelve a publicar mientras la acción siga vigente.
-- +goose StatementBegin
CREATE FUNCTION jighub_diseno_org_vaciado() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM moderation_actions WHERE organization_id = NEW.org_id AND undone_at IS NULL) THEN
        NEW.published := NULL;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER org_designs_vaciado BEFORE INSERT OR UPDATE ON org_designs FOR EACH ROW EXECUTE FUNCTION jighub_diseno_org_vaciado();
-- +goose StatementBegin
CREATE FUNCTION jighub_diseno_org_vaciado_imagen() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM moderation_actions WHERE organization_id = NEW.org_id AND undone_at IS NULL) THEN
        NEW.public := false;
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER org_design_images_vaciado BEFORE INSERT OR UPDATE ON org_design_images FOR EACH ROW EXECUTE FUNCTION jighub_diseno_org_vaciado_imagen();

-- +goose Down
DROP TRIGGER org_design_images_vaciado ON org_design_images;
DROP FUNCTION jighub_diseno_org_vaciado_imagen();
DROP TRIGGER org_designs_vaciado ON org_designs;
DROP FUNCTION jighub_diseno_org_vaciado();
DELETE FROM moderation_actions WHERE organization_id IS NOT NULL;
DROP INDEX moderation_actions_org_idx;
ALTER TABLE moderation_actions DROP CONSTRAINT moderation_actions_target;
ALTER TABLE moderation_actions DROP COLUMN organization_id;
ALTER TABLE moderation_actions ADD CONSTRAINT moderation_actions_target CHECK (num_nonnulls(project_id, user_id) = 1);
DROP TABLE org_design_images;
DROP TABLE org_designs;
