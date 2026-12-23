-- +goose Up
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe (y por eso no borra nada).
-- Borrado programado de un proyecto (internal/onboarding/borrado_programado.go): el proyecto queda archivado y se borra
-- pasado delete_at, salvo que antes se cancele. jig_id es el proyecto de jig que la persona confirmó. seen_at lo refresca el
-- trabajo mientras corre: una fila que lleva horas sin verse (respaldo restaurado, servidor parado) se aplaza, no se cumple.
CREATE TABLE project_deletions (
    project_id   uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    requested_by uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    jig_id       text NOT NULL DEFAULT '',
    was_archived boolean NOT NULL DEFAULT false,
    requested_at timestamptz NOT NULL DEFAULT now(),
    delete_at    timestamptz NOT NULL,
    seen_at      timestamptz NOT NULL DEFAULT now(),
    error        text NOT NULL DEFAULT ''
);
CREATE INDEX project_deletions_due_idx ON project_deletions (delete_at);
CREATE INDEX project_deletions_requester_idx ON project_deletions (requested_by);
SELECT jighub_rls_aplicar('project_deletions', 'project_id', 'projects', 'estricta');

-- Reabrir el proyecto o traspasarlo anula el borrado, entre por donde entre.
-- +goose StatementBegin
CREATE FUNCTION jighub_anular_borrado_programado() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM project_deletions WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: el disparador solo borra en la tabla nueva
CREATE TRIGGER borrado_programado_anulado AFTER UPDATE OF archived_at, org_id ON projects FOR EACH ROW
    WHEN ((OLD.archived_at IS NOT NULL AND NEW.archived_at IS NULL) OR OLD.org_id IS DISTINCT FROM NEW.org_id)
    EXECUTE FUNCTION jighub_anular_borrado_programado();

-- +goose Down
DROP TRIGGER borrado_programado_anulado ON projects;
DROP FUNCTION jighub_anular_borrado_programado();
DROP TABLE project_deletions;
