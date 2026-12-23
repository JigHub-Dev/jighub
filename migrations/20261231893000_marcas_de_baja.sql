-- Borrar la cuenta y volver a registrarse no quita sanciones ni bloqueos: de quien se va con alguno vigente queda la huella de su
-- correo (no la dirección) y a qué cuenta anonimizada pertenecen. Cuando otra cuenta demuestra ese correo, pasan a ella.

-- +goose Up
CREATE TABLE closed_account_marks (
    email_hash bytea NOT NULL,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE, -- la cuenta borrada
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (email_hash, user_id)
);

-- Con los permisos del dueño y sin aislamiento: las sanciones son de cualquier organización y el correo se demuestra fuera de todas.
-- +goose StatementBegin
CREATE FUNCTION jighub_pasa_marcas_de_baja() RETURNS trigger LANGUAGE plpgsql SECURITY DEFINER SET search_path FROM CURRENT AS $$
DECLARE
    antes text := coalesce(current_setting('jighub.rls', true), 'off');
    vieja uuid;
BEGIN
    IF NEW.email IS NULL OR NEW.email = '' THEN
        RETURN NEW;
    END IF;
    PERFORM set_config('jighub.rls', 'off', true);
    FOR vieja IN DELETE FROM closed_account_marks WHERE email_hash = sha256(convert_to(lower(NEW.email), 'UTF8')) RETURNING user_id LOOP
        UPDATE sanctions SET user_id = NEW.user_id WHERE user_id = vieja;
        UPDATE appeals SET user_id = NEW.user_id WHERE user_id = vieja;
        UPDATE project_blocks b SET user_id = NEW.user_id WHERE b.user_id = vieja
            AND NOT EXISTS (SELECT 1 FROM project_blocks o WHERE o.project_id = b.project_id AND o.user_id = NEW.user_id);
        UPDATE org_blocks b SET user_id = NEW.user_id WHERE b.user_id = vieja
            AND NOT EXISTS (SELECT 1 FROM org_blocks o WHERE o.org_id = b.org_id AND o.user_id = NEW.user_id);
        UPDATE user_blocks b SET blocked_id = NEW.user_id WHERE b.blocked_id = vieja AND b.blocker_id <> NEW.user_id
            AND NOT EXISTS (SELECT 1 FROM user_blocks o WHERE o.blocker_id = b.blocker_id AND o.blocked_id = NEW.user_id);
    END LOOP;
    PERFORM set_config('jighub.rls', antes, true);
    RETURN NEW;
END $$;
-- +goose StatementEnd

CREATE TRIGGER marcas_de_baja AFTER INSERT ON account_emails FOR EACH ROW EXECUTE FUNCTION jighub_pasa_marcas_de_baja();
CREATE TRIGGER marcas_de_baja AFTER INSERT ON identities FOR EACH ROW WHEN (NEW.email_verified) EXECUTE FUNCTION jighub_pasa_marcas_de_baja();

-- +goose Down
DROP TRIGGER marcas_de_baja ON account_emails;
DROP TRIGGER marcas_de_baja ON identities;
DROP FUNCTION jighub_pasa_marcas_de_baja();
DROP TABLE closed_account_marks;
