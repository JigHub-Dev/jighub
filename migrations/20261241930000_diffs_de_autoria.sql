-- Lo que la columna de autoría lee de los diffs para seguir el código movido (internal/histlineas/guardados.go). Se rehace desde
-- jig: se borra con el proyecto y al decidir el enlace, y en una fila desligada no se guarda.
-- jighub:compatible: tabla nueva; la versión anterior no la lee ni la escribe.

-- +goose Up
CREATE TABLE move_diff_cache (
    project_id  uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    scope       text NOT NULL, -- el proyecto de jig y la vista de quien pidió
    tx          bigint NOT NULL,
    path        text NOT NULL, -- '' es la lista de archivos del cambio
    data        bytea NOT NULL,
    computed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, scope, tx, path)
);
SELECT jighub_rls_aplicar('move_diff_cache', 'project_id', 'projects', 'estricta');
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON move_diff_cache FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();

-- +goose StatementBegin
CREATE FUNCTION jighub_enlace_olvida_diffs() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM move_diff_cache WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: la versión anterior desliga y enlaza igual; solo se borra además una caché que ella no usa.
CREATE TRIGGER jighub_enlace_olvida_diffs AFTER UPDATE ON projects FOR EACH ROW
    WHEN (OLD.jigd_unlinked_name IS DISTINCT FROM NEW.jigd_unlinked_name OR (OLD.jigd_doubt_ms IS NOT NULL AND NEW.jigd_doubt_ms IS NULL))
    EXECUTE FUNCTION jighub_enlace_olvida_diffs();

-- +goose Down
DROP TRIGGER jighub_enlace_olvida_diffs ON projects;
DROP FUNCTION jighub_enlace_olvida_diffs();
SELECT jighub_rls_quitar('move_diff_cache');
DROP TABLE move_diff_cache;
