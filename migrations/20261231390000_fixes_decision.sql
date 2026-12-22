-- +goose Up
-- Cuándo cierra cada `fixes #N` se decide una sola vez, al entrar el cambio en el tronco, y queda apuntado en el vínculo:
-- `entrar` (nadie prueba solo: se cierra ya), `verde` (espera @verde) o `sin_decidir` (no se pudo saber quién prueba: se decide en
-- la pasada siguiente). `a_mano`: alguien cerró el issue sin esperar las pruebas (`applied_at` es la hora de ese cierre). `previo` son los vínculos anteriores a esta columna: siguen esperando @verde y no se barren.
-- jighub:compatible: la versión anterior no escribe la columna y el valor por omisión la rellena con `previo`, que es lo que ella hace (esperar @verde).
ALTER TABLE issue_land_links ADD COLUMN close_when text NOT NULL DEFAULT 'previo' CHECK (close_when IN ('previo', 'sin_decidir', 'entrar', 'verde', 'a_mano'));
-- Por qué un `fixes` se quedó en mención: no constaba la cuenta del cambio, quien lo entró no puede cerrar ese issue, o es un commit de git. La ficha lo dice.
ALTER TABLE issue_land_links ADD COLUMN not_closed text NOT NULL DEFAULT '' CHECK (not_closed IN ('', 'sin_cuenta', 'sin_permiso', 'de_git'));

-- +goose Down
ALTER TABLE issue_land_links DROP COLUMN close_when, DROP COLUMN not_closed;
