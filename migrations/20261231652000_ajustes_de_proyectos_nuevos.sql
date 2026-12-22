-- +goose Up
-- Ajustes de una organización para sus proyectos nuevos (docs/diseno/ajustes-de-proyectos-nuevos.md): la visibilidad que se
-- propone y el juego de etiquetas con el que nace cada proyecto en lugar del de fábrica.
-- jighub:compatible: dos tablas nuevas vacías; sin filas, el disparador no hace nada.

CREATE TABLE org_new_project_settings (
    org_id     uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    -- Vacía: no hay visibilidad por omisión.
    visibility text NOT NULL DEFAULT '' CHECK (visibility IN ('', 'private', 'internal', 'public')),
    -- [{"name","color","description"}]; vacío: el juego de fábrica, como siempre.
    labels     jsonb NOT NULL DEFAULT '[]' CHECK (jsonb_typeof(labels) = 'array'),
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('org_new_project_settings', NULL, NULL, 'estricta');

-- Los proyectos que nacieron con el juego de su organización: no heredan las etiquetas de fábrica.
CREATE TABLE project_own_labels (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE
);
SELECT jighub_rls_aplicar('project_own_labels', 'project_id', 'projects', 'estricta');

-- En la base, como el tope de visibilidad: es el único punto por el que pasan todas las altas (crear, importar, plantilla,
-- derivar, registrar y la sincronización con jig).
-- +goose StatementBegin
CREATE FUNCTION jighub_juego_de_proyecto_nuevo() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    juego jsonb;
BEGIN
    SELECT labels INTO juego FROM org_new_project_settings WHERE org_id = NEW.org_id;
    IF juego IS NULL OR jsonb_array_length(juego) = 0 THEN
        RETURN NEW;
    END IF;
    INSERT INTO project_own_labels (project_id) VALUES (NEW.id) ON CONFLICT DO NOTHING;
    INSERT INTO labels (org_id, project_id, name, color, description)
    SELECT NEW.org_id, NEW.id, x.name, x.color, COALESCE(x.description, '')
    FROM jsonb_to_recordset(juego) AS x(name text, color text, description text)
    ON CONFLICT DO NOTHING;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- jighub:compatible: sin filas en org_new_project_settings no escribe nada
CREATE TRIGGER jighub_juego_de_proyecto_nuevo AFTER INSERT ON projects
    FOR EACH ROW EXECUTE FUNCTION jighub_juego_de_proyecto_nuevo();

-- +goose Down
DROP TRIGGER jighub_juego_de_proyecto_nuevo ON projects;
DROP FUNCTION jighub_juego_de_proyecto_nuevo();
SELECT jighub_rls_quitar('project_own_labels');
SELECT jighub_rls_quitar('org_new_project_settings');
DROP TABLE project_own_labels;
DROP TABLE org_new_project_settings;
