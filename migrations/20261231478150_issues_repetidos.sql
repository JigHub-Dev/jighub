-- +goose Up
-- Issues que se repiten (docs/diseno/issues-repetidos.md): cada semana o cada mes, a una hora UTC.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
CREATE TABLE recurring_issues (
    id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id      uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    title           text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    -- Texto propio, o el nombre de archivo de una plantilla de issue (entonces body va vacío).
    body            text NOT NULL DEFAULT '' CHECK (octet_length(body) <= 40960),
    template        text NOT NULL DEFAULT '' CHECK (char_length(template) <= 200),
    label_ids       uuid[] NOT NULL DEFAULT '{}',
    assignees       text[] NOT NULL DEFAULT '{}',
    type_id         uuid REFERENCES issue_types (id) ON DELETE SET NULL,
    every           text NOT NULL CHECK (every IN ('week', 'month')),
    weekday         smallint NOT NULL DEFAULT 0 CHECK (weekday BETWEEN 0 AND 6), -- 0: domingo
    month_day       smallint NOT NULL DEFAULT 1 CHECK (month_day BETWEEN 1 AND 31),
    hour            smallint NOT NULL CHECK (hour BETWEEN 0 AND 23), -- UTC
    -- El issue lo abre esta cuenta, y sus permisos se comprueban en cada pasada.
    created_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    enabled         boolean NOT NULL DEFAULT true,
    disabled_reason text NOT NULL DEFAULT '' CHECK (char_length(disabled_reason) <= 40),
    token_kind      text NOT NULL DEFAULT '' CHECK (token_kind IN ('', 'pat', 'oauth')),
    token_ref       uuid, -- sin clave ajena, como en automation_rules: si el token desaparece, se apaga
    token_perms     text[],
    token_projects  uuid[],
    token_orgs      uuid[],
    CONSTRAINT recurring_issues_token CHECK ((token_kind = '') = (token_ref IS NULL)),
    next_at         timestamptz NOT NULL,
    checked_at      timestamptz,
    last_at         timestamptz,
    last_number     integer
);
CREATE INDEX recurring_issues_project_idx ON recurring_issues (project_id);
CREATE INDEX recurring_issues_due_idx ON recurring_issues (checked_at) WHERE enabled;
SELECT jighub_rls_aplicar('recurring_issues', 'project_id', 'projects', 'estricta');

-- Al traspasar un proyecto se borran, como las automatizaciones: quien las puso respondía ante la organización de antes.
-- +goose StatementBegin
CREATE FUNCTION jighub_repetidos_al_traspasar() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    DELETE FROM recurring_issues WHERE project_id = NEW.id;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- jighub:compatible: solo borra filas de la tabla nueva.
CREATE TRIGGER recurring_issues_traspaso AFTER UPDATE OF org_id ON projects
    FOR EACH ROW WHEN (OLD.org_id IS DISTINCT FROM NEW.org_id) EXECUTE FUNCTION jighub_repetidos_al_traspasar();

-- +goose Down
DROP TRIGGER recurring_issues_traspaso ON projects;
DROP FUNCTION jighub_repetidos_al_traspasar();
SELECT jighub_rls_quitar('recurring_issues');
DROP TABLE recurring_issues;
