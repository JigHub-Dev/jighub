-- users no tiene columna website (la tienen las organizaciones): el disparador de 20261231575000 fallaba al actualizar un
-- perfil vaciado.
-- +goose Up
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_perfil_vaciado_usuario() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- Al borrar la cuenta se va también lo guardado, que son datos suyos.
    IF NEW.deleted_at IS NOT NULL AND OLD.deleted_at IS NULL THEN
        DELETE FROM moderation_actions WHERE user_id = NEW.id;
        RETURN NEW;
    END IF;
    IF jighub_perfil_vaciado(NEW.id) THEN
        NEW.display_name := NEW.handle;
        NEW.bio := '';
        NEW.company := '';
        NEW.location := '';
        NEW.avatar_url := '';
        NEW.profile_readme := '';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- +goose Down
-- La versión anterior no funcionaba: no hay a qué volver.
SELECT 1;
