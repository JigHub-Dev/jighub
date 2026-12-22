-- +goose Up
-- Propiedades obligatorias y valor por omisión (docs/diseno/propiedades-de-proyecto.md).
-- jighub:compatible: dos columnas con valor por omisión; la versión anterior no las nombra y lo que inserta las deja vacías.
ALTER TABLE org_properties ADD COLUMN required boolean NOT NULL DEFAULT false;
-- jighub:compatible: igual que la anterior
ALTER TABLE org_properties ADD COLUMN default_value text NOT NULL DEFAULT '';
-- Vacío: sin valor por omisión. En una lista tiene que ser uno de sus valores.
-- jighub:compatible: todas las filas tienen default_value vacío y la versión anterior no lo escribe
ALTER TABLE org_properties ADD CONSTRAINT org_properties_omision_check
    CHECK (default_value = '' OR (char_length(default_value) <= 100 AND (kind = 'text' OR default_value = ANY (options))));

-- En la base, como el juego de etiquetas: es el único punto por el que pasan todas las altas (crear, importar, plantilla,
-- derivar, traer una cuenta, registrar y la sincronización con jig). Un traspaso no es un alta: no pone nada.
-- +goose StatementBegin
CREATE FUNCTION jighub_propiedades_de_proyecto_nuevo() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    INSERT INTO project_property_values (project_id, property_id, value)
    SELECT NEW.id, d.id, d.default_value FROM org_properties d WHERE d.org_id = NEW.org_id AND d.default_value <> ''
    ON CONFLICT DO NOTHING;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:compatible: sin valores por omisión en org_properties no escribe nada
CREATE TRIGGER jighub_propiedades_de_proyecto_nuevo AFTER INSERT ON projects
    FOR EACH ROW EXECUTE FUNCTION jighub_propiedades_de_proyecto_nuevo();

-- +goose Down
DROP TRIGGER jighub_propiedades_de_proyecto_nuevo ON projects;
DROP FUNCTION jighub_propiedades_de_proyecto_nuevo();
ALTER TABLE org_properties DROP CONSTRAINT org_properties_omision_check;
ALTER TABLE org_properties DROP COLUMN default_value;
ALTER TABLE org_properties DROP COLUMN required;
