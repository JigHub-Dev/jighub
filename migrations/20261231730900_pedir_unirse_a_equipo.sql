-- +goose Up
-- Pedir unirse a un equipo y mantenedores de equipo (docs/diseno/pedir-unirse-a-un-equipo.md). Una columna con valor por
-- defecto y una tabla nueva: la versión anterior no escribe la primera ni conoce la segunda.
ALTER TABLE team_members ADD COLUMN maintainer boolean NOT NULL DEFAULT false;

-- Cuelga de la pertenencia a la organización: quien sale de ella pierde sus peticiones. Las resueltas se quedan para el tope
-- diario.
CREATE TABLE team_join_requests (
    id         uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     uuid        NOT NULL,
    team_id    uuid        NOT NULL,
    user_id    uuid        NOT NULL,
    status     text        NOT NULL DEFAULT 'pendiente' CHECK (status IN ('pendiente', 'aceptada', 'rechazada', 'anulada')),
    decided_by uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    decided_at timestamptz,
    FOREIGN KEY (team_id, org_id) REFERENCES teams (id, org_id) ON DELETE CASCADE,
    FOREIGN KEY (org_id, user_id) REFERENCES org_members (org_id, user_id) ON DELETE CASCADE
);
CREATE UNIQUE INDEX team_join_requests_pending_key ON team_join_requests (team_id, user_id) WHERE status = 'pendiente';
CREATE INDEX team_join_requests_user_idx ON team_join_requests (org_id, user_id, created_at);
SELECT jighub_rls_aplicar('team_join_requests', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE team_join_requests;
ALTER TABLE team_members DROP COLUMN maintainer;
