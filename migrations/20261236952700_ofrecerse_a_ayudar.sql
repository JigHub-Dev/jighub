-- +goose Up
-- Ofrecerse a ayudar (internal/community/ofrecimientos.go). Dos tablas nuevas que la versión anterior no conoce: la marca de que
-- un proyecto busca ayuda (sin fila, apagado) y los ofrecimientos. org_id lo copia del proyecto el disparador.
CREATE TABLE project_help_wanted (
    project_id uuid        PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    org_id     uuid        NOT NULL,
    marked_by  uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('project_help_wanted', 'project_id', 'projects', 'estricta');

-- root_id es la persona que responde: ella misma o la responsable del agente que se ofrece.
CREATE TABLE help_offers (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id       uuid        NOT NULL,
    project_id   uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    user_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    root_id      uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    area         text        NOT NULL DEFAULT '',
    issue_number integer,
    body         text        NOT NULL,
    status       text        NOT NULL DEFAULT 'pendiente' CHECK (status IN ('pendiente', 'aceptada', 'rechazada', 'retirada')),
    reply        text        NOT NULL DEFAULT '',
    replied_by   uuid        REFERENCES users (id) ON DELETE SET NULL,
    replied_at   timestamptz,
    decided_at   timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now()
);
-- Uno abierto por cuenta (la persona con sus agentes) y proyecto.
CREATE UNIQUE INDEX help_offers_pending_key ON help_offers (project_id, root_id) WHERE status = 'pendiente';
CREATE INDEX help_offers_project_idx ON help_offers (project_id, created_at);
CREATE INDEX help_offers_root_idx ON help_offers (root_id, created_at);
SELECT jighub_rls_aplicar('help_offers', 'project_id', 'projects', 'estricta');

-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE reports DROP CONSTRAINT reports_target_kind_check;
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE reports ADD CONSTRAINT reports_target_kind_check CHECK (target_kind IN ('user', 'project', 'discussion', 'comment', 'issue', 'proposal', 'org', 'app', 'attachment', 'url', 'snippet', 'snippet-comment', 'package', 'list', 'collection', 'wiki-image', 'help-offer')) NOT VALID;
ALTER TABLE reports VALIDATE CONSTRAINT reports_target_kind_check;

-- +goose Down
DELETE FROM reports WHERE target_kind = 'help-offer';
ALTER TABLE reports DROP CONSTRAINT reports_target_kind_check;
ALTER TABLE reports ADD CONSTRAINT reports_target_kind_check CHECK (target_kind IN ('user', 'project', 'discussion', 'comment', 'issue', 'proposal', 'org', 'app', 'attachment', 'url', 'snippet', 'snippet-comment', 'package', 'list', 'collection', 'wiki-image'));
DROP TABLE help_offers;
DROP FUNCTION IF EXISTS jighub_org_de_help_offers();
DROP TABLE project_help_wanted;
DROP FUNCTION IF EXISTS jighub_org_de_project_help_wanted();
