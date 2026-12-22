-- +goose Up
-- El aviso de la instalación (internal/aviso): lo escribe quien la administra y es de la instalación entera: sin organización
-- y sin RLS. Una sola fila como mucho. Solo una tabla nueva: la versión anterior no la conoce. Sustituye a la clave «aviso»
-- de instance_settings, que ya no se lee.
CREATE TABLE instance_announcement (
    only_one    boolean     PRIMARY KEY DEFAULT true CHECK (only_one),
    id          uuid        NOT NULL DEFAULT gen_random_uuid(),
    body        text        NOT NULL CHECK (body <> ''),
    starts_at   timestamptz NOT NULL,
    ends_at     timestamptz NOT NULL,
    incident_id uuid        REFERENCES service_incidents (id) ON DELETE SET NULL,
    author_id   uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    CHECK (ends_at > starts_at)
);

-- +goose Down
DROP TABLE instance_announcement;
