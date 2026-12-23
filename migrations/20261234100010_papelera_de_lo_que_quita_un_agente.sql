-- +goose Up
-- Papelera de lo que quita un agente (internal/papelera): antes se perdía para siempre. `data` son las filas que la base se
-- llevó (también en cascada) y las referencias que dejó vacías, para devolverlas con sus mismos identificadores. Es de un
-- tablero o de un proyecto. Vaciarla es de personas.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
CREATE TABLE trash_entries (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    project_id uuid REFERENCES projects (id) ON DELETE CASCADE,
    board_id   uuid REFERENCES boards (id) ON DELETE CASCADE,
    kind       text NOT NULL CHECK (char_length(kind) BETWEEN 1 AND 40),
    name       text NOT NULL DEFAULT '',
    data       jsonb NOT NULL,
    removed_by text NOT NULL,
    removed_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT trash_entries_de_uno CHECK ((project_id IS NULL) <> (board_id IS NULL))
);
CREATE INDEX trash_entries_board_idx ON trash_entries (board_id, removed_at DESC) WHERE board_id IS NOT NULL;
CREATE INDEX trash_entries_project_idx ON trash_entries (project_id, removed_at DESC) WHERE project_id IS NOT NULL;
SELECT jighub_rls_aplicar('trash_entries', NULL, NULL, 'estricta');
SELECT jighub_proyecto_propio('trash_entries', 'project_id');

-- Lo que la organización de origen tenía en la papelera no viaja con el proyecto.
-- +goose StatementBegin
CREATE FUNCTION jighub_papelera_al_traspasar() RETURNS trigger LANGUAGE plpgsql SET search_path FROM CURRENT AS $$
BEGIN
    DELETE FROM trash_entries WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER papelera_al_traspasar AFTER UPDATE OF org_id ON projects
    FOR EACH ROW WHEN (OLD.org_id IS DISTINCT FROM NEW.org_id) EXECUTE FUNCTION jighub_papelera_al_traspasar();

-- +goose Down
DROP TRIGGER papelera_al_traspasar ON projects;
DROP FUNCTION jighub_papelera_al_traspasar();
SELECT jighub_rls_quitar('trash_entries');
DROP TABLE trash_entries;
