-- +goose Up
-- `jighub admin proyecto motor` (internal/cambiomotor) cambia el proyecto de jig de una fila a propósito, y para eso tiene que
-- cambiar su huella. Solo pasa la transacción que nombra la fila en `jighub.reemplazo_motor`; lo demás sigue como estaba.
-- jighub:compatible: sin ese ajuste, que la versión anterior no pone, el disparador hace lo mismo que antes.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_jig_para_siempre() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF current_setting('jighub.reemplazo_motor', true) = OLD.id::text THEN
        RETURN NEW;
    END IF;
    NEW.jigd_project_id := COALESCE(OLD.jigd_project_id, NEW.jigd_project_id);
    NEW.jigd_created_ms := COALESCE(OLD.jigd_created_ms, NEW.jigd_created_ms);
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_jig_para_siempre() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.jigd_project_id := COALESCE(OLD.jigd_project_id, NEW.jigd_project_id);
    NEW.jigd_created_ms := COALESCE(OLD.jigd_created_ms, NEW.jigd_created_ms);
    RETURN NEW;
END $$;
-- +goose StatementEnd
