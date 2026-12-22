-- Los choques de `land` para las estadísticas del proyecto (docs/diseno/ESTADISTICAS.md): jig solo los dice en su diario
-- (evento `conflict`, con las rutas) y no los conserva siempre. Lo escribe internal/live; lo de más de 100 días se borra solo.
-- seq es el número del evento en el diario de jig.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE land_clashes (
    project_id uuid   NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    seq        bigint NOT NULL,
    at_ms      bigint NOT NULL,
    agent      text   NOT NULL,
    paths      text[] NOT NULL,
    PRIMARY KEY (project_id, seq)
);
CREATE INDEX land_clashes_at ON land_clashes (project_id, at_ms);
SELECT jighub_rls_aplicar('land_clashes', 'project_id', 'projects', 'estricta');

-- Lo leído de jig no pasa de un proyecto de jig a otro (igual que 20261231452500).
-- jighub:compatible: el disparador es de la tabla nueva.
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON land_clashes FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();

-- +goose StatementBegin
CREATE FUNCTION jighub_choques_fuera() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM land_clashes WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: la versión anterior desliga y enlaza igual; solo se borra además una tabla que no conoce.
CREATE TRIGGER jighub_choques_fuera AFTER UPDATE ON projects FOR EACH ROW
    WHEN (OLD.jigd_unlinked_name IS DISTINCT FROM NEW.jigd_unlinked_name OR (OLD.jigd_doubt_ms IS NOT NULL AND NEW.jigd_doubt_ms IS NULL))
    EXECUTE FUNCTION jighub_choques_fuera();

-- +goose Down
DROP TRIGGER jighub_choques_fuera ON projects;
DROP FUNCTION jighub_choques_fuera();
SELECT jighub_rls_quitar('land_clashes');
DROP TABLE land_clashes;
