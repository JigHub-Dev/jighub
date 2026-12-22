-- +goose Up
-- La puerta para gente nueva (docs/CUENTAS-Y-PERMISOS.md, «Alta y recuperación»): códigos por correo, frenos por IP y por
-- dirección, direcciones demostradas y nombres que no se pueden confundir con otros. Todo es de una persona o de la
-- instalación: sin org_id.

-- Un código enviado por correo. Solo se guarda su SHA-256 (con el id como sal). Cuando la dirección no admite lo pedido
-- (ya tiene cuenta, o no la tiene), la fila existe igual con un hash al azar: nadie distingue un caso del otro.
CREATE TABLE email_codes (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    purpose     text NOT NULL CHECK (purpose IN ('alta', 'recuperar')),
    email       text NOT NULL,
    code_hash   bytea NOT NULL,
    attempts    integer NOT NULL DEFAULT 0,
    verified_at timestamptz,
    expires_at  timestamptz NOT NULL
);
CREATE INDEX email_codes_email_idx ON email_codes (email, purpose);
CREATE INDEX email_codes_expires_idx ON email_codes (expires_at);

-- Frenos por ventana fija, en la base para que valgan entre réplicas. La clave no lleva direcciones de correo, solo su resumen.
CREATE TABLE auth_throttle (
    key          text PRIMARY KEY,
    window_start timestamptz NOT NULL DEFAULT now(),
    hits         integer NOT NULL DEFAULT 1
);

-- Direcciones que una persona demostró al crear su cuenta con correo.
CREATE TABLE account_emails (
    email       text PRIMARY KEY CHECK (email = lower(email)),
    user_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    verified_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX account_emails_user_idx ON account_emails (user_id);
CREATE INDEX users_email_lower_idx ON users (lower(email)) WHERE email IS NOT NULL;
CREATE INDEX identities_email_lower_idx ON identities (lower(email)) WHERE email IS NOT NULL;
CREATE INDEX notification_prefs_email_lower_idx ON notification_prefs (lower(email)) WHERE email <> '';

-- Lo que se ve de un nombre: sin guiones y con las letras que se confunden reducidas a una. Igual que accounts.Skeleton.
CREATE FUNCTION jighub_esqueleto(nombre text) RETURNS text LANGUAGE sql IMMUTABLE AS $$
    SELECT translate(replace(replace(replace(lower(nombre), '-', ''), 'rn', 'm'), 'vv', 'w'), '01i5', 'olls')
$$;
CREATE INDEX users_esqueleto_idx ON users (jighub_esqueleto(handle));
CREATE INDEX organizations_esqueleto_idx ON organizations (jighub_esqueleto(slug));
CREATE INDEX user_handles_esqueleto_idx ON user_handles (jighub_esqueleto(handle));

-- jighub:compatible: solo se admiten tipos de ceremonia nuevos; la versión anterior sigue escribiendo los suyos
ALTER TABLE auth_ceremonies DROP CONSTRAINT auth_ceremonies_kind_check;
-- jighub:compatible: la lista nueva contiene la anterior entera
ALTER TABLE auth_ceremonies ADD CONSTRAINT auth_ceremonies_kind_check
    CHECK (kind IN ('registro', 'entrada', 'recuperacion', 'oauth', 'agregar-passkey', 'registro-invitado', 'confirmar',
                    'registro-correo', 'recuperar', 'recuperar-passkey'));

-- El correo de actividad nace apagado (el cupo de envío es corto): se enciende en Ajustes > Avisos. Los de seguridad
-- salen siempre.
ALTER TABLE notification_prefs ALTER COLUMN email_immediate SET DEFAULT false;
ALTER TABLE notification_prefs ALTER COLUMN digest SET DEFAULT 'nunca';

-- +goose Down
ALTER TABLE notification_prefs ALTER COLUMN email_immediate SET DEFAULT true;
ALTER TABLE notification_prefs ALTER COLUMN digest SET DEFAULT 'dia';
DELETE FROM auth_ceremonies WHERE kind IN ('registro-correo', 'recuperar', 'recuperar-passkey');
ALTER TABLE auth_ceremonies DROP CONSTRAINT auth_ceremonies_kind_check;
ALTER TABLE auth_ceremonies ADD CONSTRAINT auth_ceremonies_kind_check
    CHECK (kind IN ('registro', 'entrada', 'recuperacion', 'oauth', 'agregar-passkey', 'registro-invitado', 'confirmar'));
DROP INDEX user_handles_esqueleto_idx, organizations_esqueleto_idx, users_esqueleto_idx,
    notification_prefs_email_lower_idx, identities_email_lower_idx, users_email_lower_idx;
DROP FUNCTION jighub_esqueleto(text);
DROP TABLE account_emails;
DROP TABLE auth_throttle;
DROP TABLE email_codes;
