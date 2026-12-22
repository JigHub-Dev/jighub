-- +goose Up
-- Reportes de seguridad privados (internal/secreports, docs/diseno/REPORTES-DE-SEGURIDAD.md). Todo se añade: la versión
-- anterior sigue funcionando. Quién ve cada reporte lo decide el servicio; aquí solo se separa por organización.
CREATE TABLE security_reports (
    id                uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id        uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    reporter_id       uuid        REFERENCES users (id) ON DELETE SET NULL,
    reporter_name     text        NOT NULL,
    title             text        NOT NULL CHECK (octet_length(title) BETWEEN 1 AND 800),
    body              text        NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 20000),
    affected          text        NOT NULL DEFAULT '' CHECK (octet_length(affected) <= 800),
    credit            boolean     NOT NULL DEFAULT false,
    state             text        NOT NULL DEFAULT 'abierto' CHECK (state IN ('abierto', 'aceptado', 'descartado', 'publicado')),
    state_note        text        NOT NULL DEFAULT '' CHECK (octet_length(state_note) <= 4000),
    advisory_title    text        NOT NULL DEFAULT '' CHECK (octet_length(advisory_title) <= 800),
    advisory_body     text        NOT NULL DEFAULT '' CHECK (octet_length(advisory_body) <= 20000),
    advisory_affected text        NOT NULL DEFAULT '' CHECK (octet_length(advisory_affected) <= 800),
    advisory_credit   text        NOT NULL DEFAULT '',
    fixed_tx          bigint      CHECK (fixed_tx > 0),
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    published_at      timestamptz
);
CREATE INDEX security_reports_project_idx ON security_reports (project_id, created_at DESC);
CREATE INDEX security_reports_reporter_idx ON security_reports (reporter_id) WHERE reporter_id IS NOT NULL;
SELECT jighub_rls_aplicar('security_reports', 'project_id', 'projects', 'estricta');

CREATE TABLE security_report_messages (
    id          bigserial   PRIMARY KEY,
    report_id   uuid        NOT NULL REFERENCES security_reports (id) ON DELETE CASCADE,
    project_id  uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    author_id   uuid        REFERENCES users (id) ON DELETE SET NULL,
    author_name text        NOT NULL,
    maintainer  boolean     NOT NULL,
    body        text        NOT NULL CHECK (octet_length(body) BETWEEN 1 AND 10000),
    created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX security_report_messages_report_idx ON security_report_messages (report_id, id);
CREATE INDEX security_report_messages_author_idx ON security_report_messages (author_id) WHERE author_id IS NOT NULL;
SELECT jighub_rls_aplicar('security_report_messages', 'project_id', 'projects', 'estricta');
