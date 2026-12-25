-- +goose Up
-- Avisar a los procesos de jighub de lo que tienen que hacer, en vez de que pregunten cada segundo (internal/timbre). El aviso sale al
-- confirmarse el cambio. Los disparadores de la cola van aparte (internal/db/timbre.go): su tabla la crea River.
-- jighub:compatible: función y disparadores nuevos; la versión anterior no escucha y sigue preguntando.
-- +goose StatementBegin
CREATE FUNCTION jighub_tocar() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_notify(TG_TABLE_SCHEMA || '.jighub', TG_ARGV[0]);
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER jighub_timbre AFTER INSERT ON jigd_cortes FOR EACH STATEMENT EXECUTE FUNCTION jighub_tocar('cortes');
CREATE TRIGGER jighub_timbre AFTER INSERT OR UPDATE ON jig_pending_closes FOR EACH STATEMENT EXECUTE FUNCTION jighub_tocar('cierres');
CREATE TRIGGER jighub_timbre_dudas AFTER UPDATE ON projects FOR EACH ROW
    WHEN ((OLD.jigd_doubt_ms IS NOT NULL, OLD.jigd_doubt_taken, OLD.jigd_project) IS DISTINCT FROM (NEW.jigd_doubt_ms IS NOT NULL, NEW.jigd_doubt_taken, NEW.jigd_project))
    EXECUTE FUNCTION jighub_tocar('dudas');
CREATE TRIGGER jighub_timbre_borrado AFTER DELETE ON projects FOR EACH ROW WHEN (OLD.jigd_doubt_ms IS NOT NULL)
    EXECUTE FUNCTION jighub_tocar('dudas');

-- +goose Down
DROP TRIGGER jighub_timbre_borrado ON projects;
DROP TRIGGER jighub_timbre_dudas ON projects;
DROP TRIGGER jighub_timbre ON jig_pending_closes;
DROP TRIGGER jighub_timbre ON jigd_cortes;
DROP FUNCTION jighub_tocar();
