-- +goose Up
-- Avisos en el teléfono (docs/diseno/telefono.md): una fila por navegador que aceptó recibirlos, atada a la sesión con la que se
-- activó. Sin sesión viva no recibe: al cerrarla o borrarla la columna queda en NULL y la fila conserva las preferencias hasta que
-- la persona vuelve a entrar ahí. Confirmar la identidad cambia sessions.token_hash y la fila lo sigue.
CREATE TABLE push_devices (
    id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id            uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    session_token_hash bytea REFERENCES sessions (token_hash) ON DELETE SET NULL ON UPDATE CASCADE,
    endpoint           text NOT NULL UNIQUE CHECK (length(endpoint) <= 2048),
    p256dh             bytea NOT NULL,
    auth               bytea NOT NULL,
    name               text NOT NULL DEFAULT '',
    tz                 text NOT NULL DEFAULT 'UTC',
    broken             boolean NOT NULL DEFAULT true,  -- algo se rompió
    review             boolean NOT NULL DEFAULT true,  -- te piden revisión o aprobación
    mentions           boolean NOT NULL DEFAULT true,  -- te mencionan
    show_text          boolean NOT NULL DEFAULT false, -- el aviso dice de qué trata
    quiet_from         smallint CHECK (quiet_from BETWEEN 0 AND 1439), -- minutos desde las 00:00 en tz; NULL: sin silencio
    quiet_to           smallint CHECK (quiet_to BETWEEN 0 AND 1439),
    seen_until         timestamptz NOT NULL DEFAULT now(), -- hasta dónde se le avisó
    next_at            timestamptz NOT NULL DEFAULT now(), -- antes de esto no se le envía
    failures           int NOT NULL DEFAULT 0,
    created_at         timestamptz NOT NULL DEFAULT now(),
    CHECK ((quiet_from IS NULL) = (quiet_to IS NULL))
);
CREATE INDEX push_devices_user_idx ON push_devices (user_id);
CREATE INDEX push_devices_session_idx ON push_devices (session_token_hash);
CREATE INDEX push_devices_next_idx ON push_devices (next_at);

-- El aviso de la conversación que pasó el cupo de correo (internal/conv): tampoco sale al teléfono.
ALTER TABLE conv_notices ADD COLUMN mail_capped boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE conv_notices DROP COLUMN mail_capped;
DROP TABLE push_devices;
