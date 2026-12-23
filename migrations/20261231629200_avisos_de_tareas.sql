-- +goose Up
-- Los avisos «tarea-espera» (internal/web/avisos_tareas.go) nombran tareas y archivos de jig.toml. También se leen de jig: la
-- guarda que no deja guardar nada de jig en una fila desligada pasa a conocerlos (accounts.jigEvents).
-- jighub:compatible: la versión anterior no escribe esa clase; lo demás queda como estaba.
CREATE TRIGGER b_solo_enlazada_tarea_espera BEFORE INSERT ON events FOR EACH ROW
    WHEN (NEW.kind = 'tarea-espera')
    EXECUTE FUNCTION jighub_solo_enlazada();

-- +goose Down
DROP TRIGGER b_solo_enlazada_tarea_espera ON events;
