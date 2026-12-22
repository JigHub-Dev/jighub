-- +goose Up
-- jighub:compatible: dos tablas nuevas vacías; sin filas, el disparador de visibilidad no rechaza nada.
-- Reglas de organización (docs/diseno/reglas-de-organizacion.md): el mínimo que una organización pide a todos sus proyectos y
-- lo que un proyecto añade. Rige lo más estricto de las dos. tokens_since es desde cuándo rige el tope de días actual: lo
-- emitido antes no se corta de golpe. tokens_cut_at y tokens_cut_days los pone quien pulsa «Revocar»: lo anterior a esa hora
-- que no cumplía ese tope pierde el plazo de gracia.
CREATE TABLE org_rules (
    org_id         uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    max_visibility text NOT NULL DEFAULT 'public' CHECK (max_visibility IN ('public', 'internal', 'private')),
    require_review boolean NOT NULL DEFAULT false,
    max_token_days int CHECK (max_token_days BETWEEN 1 AND 90),
    tokens_since   timestamptz,
    tokens_cut_at  timestamptz,
    tokens_cut_days int,
    updated_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at     timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('org_rules', NULL, NULL, 'estricta');

CREATE TABLE project_rules (
    project_id     uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    require_review boolean NOT NULL DEFAULT false,
    max_token_days int CHECK (max_token_days BETWEEN 1 AND 90),
    tokens_since   timestamptz,
    tokens_cut_at  timestamptz,
    tokens_cut_days int,
    updated_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at     timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('project_rules', 'project_id', 'projects', 'estricta');

-- El tope de visibilidad lo hace cumplir la base, como el de las copias: vale para cualquier camino que escriba la fila.
-- Solo rechaza abrir (o entrar ya abierto): lo que ya estaba por encima se queda como está y puede cerrarse por pasos.
-- +goose StatementBegin
CREATE FUNCTION jighub_regla_de_visibilidad() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    tope text;
BEGIN
    IF TG_OP = 'UPDATE' AND NEW.org_id = OLD.org_id AND jighub_rango(NEW.visibility) <= jighub_rango(OLD.visibility) THEN
        RETURN NEW;
    END IF;
    SELECT max_visibility INTO tope FROM org_rules WHERE org_id = NEW.org_id;
    IF tope IS NULL OR jighub_rango(NEW.visibility) <= jighub_rango(tope) THEN
        RETURN NEW;
    END IF;
    -- Un alta que choca con una fila que ya está (ON CONFLICT) la juzga la rama de UPDATE.
    IF TG_OP = 'INSERT' AND EXISTS (SELECT 1 FROM projects WHERE org_id = NEW.org_id AND jigd_project = NEW.jigd_project) THEN
        RETURN NEW;
    END IF;
    RAISE EXCEPTION 'la organización no admite esa visibilidad'
        USING ERRCODE = 'check_violation', CONSTRAINT = 'jighub_regla_de_visibilidad';
END $$;
-- +goose StatementEnd
-- jighub:compatible: sin filas en org_rules no rechaza nada de lo que escribe la versión anterior
CREATE TRIGGER jighub_regla_de_visibilidad BEFORE INSERT OR UPDATE OF visibility, org_id ON projects
    FOR EACH ROW EXECUTE FUNCTION jighub_regla_de_visibilidad();

-- +goose Down
DROP TRIGGER jighub_regla_de_visibilidad ON projects;
DROP FUNCTION jighub_regla_de_visibilidad();
SELECT jighub_rls_quitar('project_rules');
SELECT jighub_rls_quitar('org_rules');
DROP TABLE project_rules;
DROP TABLE org_rules;
