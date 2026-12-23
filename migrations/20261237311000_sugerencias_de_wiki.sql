-- +goose Up
-- Sugerencias a la wiki (internal/wiki/sugerencias.go): quien la lee y no puede editarla propone un cambio o una página, y
-- quien mantiene lo acepta o lo rechaza. Apagado por omisión. El texto vive solo aquí, así que se puede borrar de verdad.

-- jighub:compatible: columnas nuevas con valor por defecto; la versión anterior no las lee ni las escribe
ALTER TABLE wiki_settings ADD COLUMN suggestions_on boolean NOT NULL DEFAULT false;
-- jighub:compatible: columnas nuevas con valor por defecto; la versión anterior no las lee ni las escribe
ALTER TABLE wiki_settings ADD COLUMN last_suggestion integer NOT NULL DEFAULT 0;

-- page_id vacío: es una página nueva. base_rev y base_title son la versión y el título que vio quien sugirió. owner_id es la
-- cuenta que responde (un agente cuenta en los topes de su persona). El texto se vacía al aceptar y al retirar.
CREATE TABLE wiki_suggestions (
    id           uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id   uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    number       integer     NOT NULL,
    page_id      uuid        REFERENCES wiki_pages (id) ON DELETE CASCADE,
    base_rev     integer     NOT NULL DEFAULT 0,
    base_title   text        NOT NULL DEFAULT '',
    title        text        NOT NULL,
    body         text        NOT NULL,
    note         text        NOT NULL DEFAULT '',
    author_id    uuid        REFERENCES users (id) ON DELETE CASCADE,
    owner_id     uuid        NOT NULL,
    author_kind  text        NOT NULL,
    author_name  text        NOT NULL,
    state        text        NOT NULL DEFAULT 'abierta' CHECK (state IN ('abierta', 'aceptada', 'rechazada', 'retirada')),
    reason       text        NOT NULL DEFAULT '',
    decided_by   uuid        REFERENCES users (id) ON DELETE SET NULL,
    decided_name text        NOT NULL DEFAULT '',
    decided_at   timestamptz,
    accepted_rev integer     NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT wiki_suggestions_number UNIQUE (project_id, number)
);
CREATE INDEX wiki_suggestions_open_idx ON wiki_suggestions (project_id, owner_id) WHERE state = 'abierta';
CREATE INDEX wiki_suggestions_page_idx ON wiki_suggestions (page_id) WHERE page_id IS NOT NULL;
CREATE INDEX wiki_suggestions_author_idx ON wiki_suggestions (author_id) WHERE author_id IS NOT NULL;
CREATE INDEX wiki_suggestions_decided_idx ON wiki_suggestions (decided_by) WHERE decided_by IS NOT NULL;

SELECT jighub_rls_aplicar('wiki_suggestions', 'project_id', 'projects', 'estricta');

-- Eliminar para siempre texto de una página borra sus sugerencias: llevan copias de ese texto.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_wiki_sugerencias_purga() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    texto uuid;
BEGIN
    IF TG_TABLE_NAME = 'conv_comments' THEN
        texto := NEW.id;
    ELSE
        texto := NEW.comment_id;
    END IF;
    DELETE FROM wiki_suggestions s USING wiki_pages p WHERE p.id = s.page_id AND p.comment_id = texto;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- jighub:compatible: solo borra filas de una tabla que la versión anterior no conoce
CREATE TRIGGER wiki_sugerencias_purga_version AFTER UPDATE OF purged_at ON conv_revisions
    FOR EACH ROW WHEN (NEW.purged_at IS NOT NULL) EXECUTE FUNCTION jighub_wiki_sugerencias_purga();
-- jighub:compatible: solo borra filas de una tabla que la versión anterior no conoce
CREATE TRIGGER wiki_sugerencias_purga_pagina AFTER UPDATE OF purged_at ON conv_comments
    FOR EACH ROW WHEN (NEW.purged_at IS NOT NULL AND NEW.subject_kind = 'wiki') EXECUTE FUNCTION jighub_wiki_sugerencias_purga();

-- Una sugerencia se puede reportar, como el resto de lo que escribe gente de fuera.
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE reports DROP CONSTRAINT reports_target_kind_check;
-- jighub:compatible: solo amplía los valores admitidos
ALTER TABLE reports ADD CONSTRAINT reports_target_kind_check CHECK (target_kind IN ('user', 'project', 'discussion', 'comment', 'issue', 'proposal', 'org', 'app', 'attachment', 'url', 'snippet', 'snippet-comment', 'package', 'list', 'collection', 'wiki-image', 'help-offer', 'wiki-suggestion')) NOT VALID;
ALTER TABLE reports VALIDATE CONSTRAINT reports_target_kind_check;

-- +goose Down
DELETE FROM reports WHERE target_kind = 'wiki-suggestion';
ALTER TABLE reports DROP CONSTRAINT reports_target_kind_check;
ALTER TABLE reports ADD CONSTRAINT reports_target_kind_check CHECK (target_kind IN ('user', 'project', 'discussion', 'comment', 'issue', 'proposal', 'org', 'app', 'attachment', 'url', 'snippet', 'snippet-comment', 'package', 'list', 'collection', 'wiki-image', 'help-offer'));
DROP TRIGGER wiki_sugerencias_purga_pagina ON conv_comments;
DROP TRIGGER wiki_sugerencias_purga_version ON conv_revisions;
DROP FUNCTION jighub_wiki_sugerencias_purga();
SELECT jighub_rls_quitar('wiki_suggestions');
DROP TABLE wiki_suggestions;
ALTER TABLE wiki_settings DROP COLUMN last_suggestion;
ALTER TABLE wiki_settings DROP COLUMN suggestions_on;
