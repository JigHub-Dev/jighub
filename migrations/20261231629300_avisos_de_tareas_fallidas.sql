-- +goose Up
-- Los avisos «tarea-fallo» nombran la tarea y el @N que se ejecutó: la guarda de las filas desligadas de jig los conoce.
-- jighub:compatible: la versión anterior no escribe esa clase; lo demás queda como estaba.
CREATE TRIGGER b_solo_enlazada_tarea_fallo BEFORE INSERT ON events FOR EACH ROW
    WHEN (NEW.kind = 'tarea-fallo')
    EXECUTE FUNCTION jighub_solo_enlazada();

-- +goose Down
DROP TRIGGER b_solo_enlazada_tarea_fallo ON events;
