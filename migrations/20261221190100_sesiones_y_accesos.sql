-- +goose Up
-- Sesiones activas y aviso de acceso nuevo (docs/CUENTAS-Y-PERMISOS.md, «Sesiones y accesos nuevos»).
-- La sesión recuerda desde dónde se abrió y desde dónde se usó por última vez, con una etiqueta legible del dispositivo.
-- `id` es el identificador público de la sesión (el que viaja en los formularios); el token y su hash nunca salen del servidor.
ALTER TABLE sessions
    ADD COLUMN id      uuid NOT NULL DEFAULT gen_random_uuid(),
    ADD COLUMN ip      text NOT NULL DEFAULT '',
    ADD COLUMN last_ip text NOT NULL DEFAULT '',
    ADD COLUMN device  text NOT NULL DEFAULT '';
CREATE UNIQUE INDEX sessions_id_idx ON sessions (id);

-- Dispositivos conocidos de una cuenta. La huella es familia de navegador + sistema operativo + red (/24 en IPv4, /48 en IPv6):
-- una actualización del navegador o una IP vecina no cuentan como dispositivo nuevo.
CREATE TABLE known_devices (
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    fingerprint   text NOT NULL,
    label         text NOT NULL,
    first_ip      text NOT NULL DEFAULT '',
    last_ip       text NOT NULL DEFAULT '',
    first_seen_at timestamptz NOT NULL DEFAULT now(),
    last_seen_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, fingerprint)
);
CREATE INDEX known_devices_seen_idx ON known_devices (last_seen_at);

-- Aviso de acceso nuevo para la persona: se muestra en jighub hasta que mira la pantalla de sesiones. `session_id` es la sesión
-- que lo originó (esa sesión no ve su propio aviso). Sin correo todavía: este es el único canal.
CREATE TABLE login_alerts (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    session_id uuid NOT NULL,
    device     text NOT NULL,
    ip         text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now(),
    seen_at    timestamptz
);
CREATE INDEX login_alerts_open_idx ON login_alerts (user_id, created_at DESC) WHERE seen_at IS NULL;

-- +goose Down
DROP TABLE login_alerts;
DROP TABLE known_devices;
DROP INDEX sessions_id_idx;
ALTER TABLE sessions DROP COLUMN device, DROP COLUMN last_ip, DROP COLUMN ip, DROP COLUMN id;
