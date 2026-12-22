-- +goose Up
-- La subida de historia git deja un evento «historia» (internal/live/historia.go). También se lee de jig: la guarda que no deja
-- guardar nada de jig en una fila desligada pasa a conocerlo (accounts.jigEvents).
-- jighub:compatible: la versión anterior no escribe esa clase; lo demás queda como estaba.
CREATE TRIGGER b_solo_enlazada_historia BEFORE INSERT ON events FOR EACH ROW
    WHEN (NEW.kind = 'historia')
    EXECUTE FUNCTION jighub_solo_enlazada();

-- +goose Down
DROP TRIGGER b_solo_enlazada_historia ON events;
