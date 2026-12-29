-- El buscador de código es el del motor: los trabajos `index_code` que queden en la cola ya no tienen quien los haga. Se
-- cancelan, no se borran: River quita los acabados a su hora.

-- +goose Up
-- River crea su tabla después de goose: en una base nueva todavía no está.
-- jighub:corte: con la versión anterior en marcha volvería a encolarlos.
-- +goose StatementBegin
DO $$ BEGIN
    IF to_regclass('river_job') IS NOT NULL THEN
        UPDATE river_job SET state = 'cancelled', finalized_at = now() WHERE kind = 'index_code' AND finalized_at IS NULL;
    END IF;
END $$;
-- +goose StatementEnd

-- +goose Down
-- Nada que reponer: la versión que los usa los vuelve a pedir sola.
SELECT 1;
