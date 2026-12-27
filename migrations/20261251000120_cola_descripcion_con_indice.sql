-- El disparador de la cola comparaba i.number::text = NEW.subject_key, que no puede usar el índice (project_id, number): cada
-- alta o edición de una descripción recorría todos los issues del proyecto. Casa lo mismo que antes (solo el número escrito tal
-- cual) y una clave que no es un número sigue sin casar con nada.
-- jighub:compatible: redefine la función con el mismo efecto; la versión anterior no nota la diferencia.
-- +goose Up
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cola_descripcion() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    numero bigint; -- bigint: diez cifras no desbordan y se compara con el índice igual
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF OLD.body IS NOT DISTINCT FROM NEW.body THEN
            RETURN NULL;
        END IF;
    END IF;
    IF NEW.subject_key !~ '^[1-9][0-9]{0,9}$' THEN
        RETURN NULL;
    END IF;
    numero := NEW.subject_key;
    UPDATE issue_queue q SET changed = true FROM issues i
    WHERE q.issue_id = i.id AND i.project_id = NEW.project_id AND i.number = numero;
    UPDATE issue_queue_closed c SET changed = true FROM issues i
    WHERE c.issue_id = i.id AND i.project_id = NEW.project_id AND i.number = numero;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_cola_descripcion() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'UPDATE' THEN
        IF OLD.body IS NOT DISTINCT FROM NEW.body THEN
            RETURN NULL;
        END IF;
    END IF;
    UPDATE issue_queue q SET changed = true FROM issues i
    WHERE q.issue_id = i.id AND i.project_id = NEW.project_id AND i.number::text = NEW.subject_key;
    UPDATE issue_queue_closed c SET changed = true FROM issues i
    WHERE c.issue_id = i.id AND i.project_id = NEW.project_id AND i.number::text = NEW.subject_key;
    RETURN NULL;
END $$;
-- +goose StatementEnd
