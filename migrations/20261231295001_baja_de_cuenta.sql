-- +goose Up
-- Borrar la propia cuenta (docs/CUENTAS-Y-PERMISOS.md, «Tus datos y borrar la cuenta»). La fila de la cuenta se queda, sin
-- datos personales y marcada: así lo que escribió en proyectos ajenos sigue teniendo autor, y sus nombres no vuelven a usarse.
ALTER TABLE users ADD COLUMN deleted_at timestamptz;

-- Un nombre que fue de una cuenta borrada no lo toma nadie, venga de donde venga el alta (registro, agente, SSO o SCIM).
-- +goose StatementBegin
CREATE FUNCTION jighub_nombre_retirado() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM user_handles h JOIN users u ON u.id = h.user_id
               WHERE u.deleted_at IS NOT NULL AND u.id <> NEW.id
                 AND jighub_esqueleto(h.handle) = jighub_esqueleto(NEW.handle)) THEN
        RAISE EXCEPTION 'jighub: el nombre % no se puede usar', NEW.handle USING ERRCODE = 'unique_violation';
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- jighub:compatible: solo rechaza nombres de cuentas borradas, y con la versión anterior todavía no hay ninguna
CREATE TRIGGER users_nombre_retirado BEFORE INSERT OR UPDATE OF handle ON users
    FOR EACH ROW EXECUTE FUNCTION jighub_nombre_retirado();

-- +goose Down
DROP TRIGGER users_nombre_retirado ON users;
DROP FUNCTION jighub_nombre_retirado();
ALTER TABLE users DROP COLUMN deleted_at;
