-- +goose Up
-- jighub:compatible: dos tablas nuevas y vacías; el disparador solo borra filas de una de ellas. El binario anterior no las
-- lee ni las escribe.
-- Propiedades propias de los proyectos de una organización (docs/diseno/propiedades-de-proyecto.md). Las definen los dueños;
-- cada proyecto tiene como mucho un valor por propiedad.
CREATE TABLE org_properties (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name       text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 40),
    kind       text NOT NULL CHECK (kind IN ('text', 'list')),
    -- Solo las de lista tienen valores posibles.
    options    text[] NOT NULL DEFAULT '{}' CHECK (cardinality(options) <= 50 AND (kind = 'list') = (cardinality(options) > 0)),
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX org_properties_nombre_idx ON org_properties (org_id, lower(name));
SELECT jighub_rls_aplicar('org_properties', NULL, NULL, 'estricta');

CREATE TABLE project_property_values (
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    property_id uuid NOT NULL REFERENCES org_properties (id) ON DELETE CASCADE,
    value       text NOT NULL CHECK (char_length(value) BETWEEN 1 AND 100),
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, property_id)
);
CREATE INDEX project_property_values_propiedad_idx ON project_property_values (property_id);
SELECT jighub_rls_aplicar('project_property_values', 'project_id', 'projects', 'estricta');

-- Las propiedades son de la organización: un proyecto que se traspasa no se lleva sus valores.
-- +goose StatementBegin
CREATE FUNCTION jighub_propiedades_al_traspasar() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    DELETE FROM project_property_values WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: sin filas en project_property_values no hace nada
CREATE TRIGGER jighub_propiedades_al_traspasar AFTER UPDATE OF org_id ON projects
    FOR EACH ROW WHEN (OLD.org_id IS DISTINCT FROM NEW.org_id) EXECUTE FUNCTION jighub_propiedades_al_traspasar();

-- +goose Down
DROP TRIGGER jighub_propiedades_al_traspasar ON projects;
DROP FUNCTION jighub_propiedades_al_traspasar();
SELECT jighub_rls_quitar('project_property_values');
SELECT jighub_rls_quitar('org_properties');
DROP TABLE project_property_values;
DROP TABLE org_properties;
