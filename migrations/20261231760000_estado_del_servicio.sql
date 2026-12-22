-- +goose Up
-- Incidentes de la página pública de estado. Los escribe quien administra la instalación y son de la instalación entera: sin
-- organización y sin RLS. Solo tablas nuevas: la versión anterior no las conoce.
CREATE TABLE service_incidents (
    id        uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    title     text        NOT NULL CHECK (title <> ''),
    part      text        NOT NULL DEFAULT '' CHECK (part IN ('', 'web', 'codigo', 'trabajos')),
    opened_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    opened_at timestamptz NOT NULL DEFAULT now(),
    closed_at timestamptz
);
CREATE INDEX service_incidents_closed_idx ON service_incidents (closed_at);

CREATE TABLE service_incident_updates (
    id          bigint      GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    incident_id uuid        NOT NULL REFERENCES service_incidents (id) ON DELETE CASCADE,
    body        text        NOT NULL CHECK (body <> ''),
    author_id   uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX service_incident_updates_incident_idx ON service_incident_updates (incident_id, id);

-- +goose Down
DROP TABLE service_incident_updates;
DROP TABLE service_incidents;
