-- +goose Up
-- Un aviso de seguridad va a la dirección que regía cuando pasó el hecho, aunque se cambie antes de que salga el correo. Aquí
-- queda cada dirección que dejó de regir para los avisos de una cuenta: la de la cuenta (users.email) y, si no hay, la de
-- avisos (notification_prefs.email). Los disparadores cubren todas las vías que las cambian.
CREATE TABLE former_security_addresses (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    address     text NOT NULL,
    replaced_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX former_security_addresses_user_idx ON former_security_addresses (user_id, replaced_at);

-- +goose StatementBegin
CREATE FUNCTION jighub_former_account_email() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    notice text;
    old_address text;
BEGIN
    SELECT p.email INTO notice FROM notification_prefs p WHERE p.user_id = NEW.id;
    old_address := COALESCE(NULLIF(OLD.email, ''), notice, '');
    IF old_address <> '' AND lower(old_address) <> lower(COALESCE(NULLIF(NEW.email, ''), notice, '')) THEN
        INSERT INTO former_security_addresses (user_id, address) VALUES (NEW.id, old_address);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION jighub_former_notice_email() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    -- Con correo de cuenta, la dirección de avisos no decide a dónde van los de seguridad.
    IF OLD.email <> '' AND lower(OLD.email) <> lower(NEW.email)
       AND NOT EXISTS (SELECT 1 FROM users u WHERE u.id = NEW.user_id AND COALESCE(u.email, '') <> '') THEN
        INSERT INTO former_security_addresses (user_id, address) VALUES (NEW.user_id, OLD.email);
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd

CREATE TRIGGER users_former_email AFTER UPDATE OF email ON users
    FOR EACH ROW EXECUTE FUNCTION jighub_former_account_email();
CREATE TRIGGER notification_prefs_former_email AFTER UPDATE OF email ON notification_prefs
    FOR EACH ROW EXECUTE FUNCTION jighub_former_notice_email();

-- Un aviso de seguridad sale aunque esté hecho: el índice de pendientes no puede dejarlo fuera.
DROP INDEX notifications_email_idx;
CREATE INDEX notifications_email_idx ON notifications (user_id, created_at) WHERE emailed_at IS NULL AND (kind = 'seguridad' OR state <> 'hecha');

-- +goose Down
DROP INDEX notifications_email_idx;
CREATE INDEX notifications_email_idx ON notifications (urgency, emailed_at) WHERE emailed_at IS NULL AND state <> 'hecha';
DROP TRIGGER notification_prefs_former_email ON notification_prefs;
DROP TRIGGER users_former_email ON users;
DROP FUNCTION jighub_former_notice_email();
DROP FUNCTION jighub_former_account_email();
DROP TABLE former_security_addresses;
