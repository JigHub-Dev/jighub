-- +goose Up
-- Wiki del proyecto (docs/diseno/WIKI.md). El texto de cada página es la descripción del sujeto («wiki», número) en
-- conv_comments: versiones, moderación, cuota y eliminación son los de la conversación. Aquí va lo que la conversación no
-- sabe: título, dirección, motivo de cada versión, direcciones viejas, imágenes y el ajuste de quién edita.

-- wiki_settings.last_number numera las páginas del proyecto; su fila es además el cerrojo que pone en fila las altas.
CREATE TABLE wiki_settings (
    project_id       uuid    PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    maintainers_only boolean NOT NULL DEFAULT false,
    last_number      integer NOT NULL DEFAULT 0
);

-- rev es la revisión del texto en conv_comments. solo_author_id es quien la creó mientras nadie más la haya cambiado: solo
-- entonces puede eliminar sus versiones sin segunda persona.
CREATE TABLE wiki_pages (
    id             uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id     uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    number         integer     NOT NULL,
    slug           text        NOT NULL,
    title          text        NOT NULL,
    comment_id     uuid        NOT NULL REFERENCES conv_comments (id) ON DELETE CASCADE,
    rev            integer     NOT NULL,
    solo_author_id uuid        REFERENCES users (id) ON DELETE SET NULL,
    created_at     timestamptz NOT NULL DEFAULT now(),
    updated_at     timestamptz NOT NULL DEFAULT now(),
    deleted_at     timestamptz,
    CONSTRAINT wiki_pages_number UNIQUE (project_id, number)
);
CREATE UNIQUE INDEX wiki_pages_slug_idx ON wiki_pages (project_id, slug) WHERE deleted_at IS NULL;
CREATE INDEX wiki_pages_comment_idx ON wiki_pages (comment_id);
CREATE INDEX wiki_pages_solo_author_idx ON wiki_pages (solo_author_id) WHERE solo_author_id IS NOT NULL;

-- Una fila por versión guardada: lo que se enseña en la historia. note es el porqué.
CREATE TABLE wiki_revisions (
    page_id     uuid        NOT NULL REFERENCES wiki_pages (id) ON DELETE CASCADE,
    project_id  uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    rev         integer     NOT NULL,
    title       text        NOT NULL,
    slug        text        NOT NULL,
    note        text        NOT NULL DEFAULT '',
    author_id   uuid        REFERENCES users (id) ON DELETE SET NULL,
    author_kind text        NOT NULL,
    author_name text        NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (page_id, rev)
);
CREATE INDEX wiki_revisions_project_idx ON wiki_revisions (project_id);
CREATE INDEX wiki_revisions_author_idx ON wiki_revisions (author_id) WHERE author_id IS NOT NULL;

-- Direcciones que una página tuvo antes de renombrarse: redirigen a la actual.
CREATE TABLE wiki_aliases (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    slug       text NOT NULL,
    page_id    uuid NOT NULL REFERENCES wiki_pages (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, slug)
);
CREATE INDEX wiki_aliases_page_idx ON wiki_aliases (page_id);

-- Imágenes subidas a la wiki, siempre recodificadas por jighub (sin metadatos). Borrarlas borra la fila.
CREATE TABLE wiki_images (
    id               uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id       uuid        NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    name             text        NOT NULL,
    mime             text        NOT NULL,
    data             bytea       NOT NULL,
    uploaded_by      uuid        REFERENCES users (id) ON DELETE SET NULL,
    uploaded_by_name text        NOT NULL,
    uploaded_at      timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX wiki_images_project_idx ON wiki_images (project_id, uploaded_at);
CREATE INDEX wiki_images_uploader_idx ON wiki_images (uploaded_by) WHERE uploaded_by IS NOT NULL;

-- Aislamiento por organización (docs/CUENTAS-Y-PERMISOS.md «Tabla nueva»).
SELECT jighub_rls_aplicar('wiki_settings', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('wiki_pages', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('wiki_revisions', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('wiki_aliases', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('wiki_images', 'project_id', 'projects', 'estricta');

-- Eliminar de verdad el texto de una versión (conv) elimina también lo que de ella se guarda aquí (motivo, título, dirección y la
-- redirección desde esa dirección); la que la conversación deja de conservar (poda) pierde además su fila. Va en la base para que
-- valga por cualquier camino.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_wiki_olvida_version() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    texto  uuid;
    numero integer;
    pagina uuid;
    vieja  text;
BEGIN
    IF TG_OP = 'DELETE' THEN
        texto := OLD.comment_id;
        numero := OLD.rev;
    ELSE
        texto := NEW.comment_id;
        numero := NEW.rev;
    END IF;
    SELECT p.id INTO pagina FROM wiki_pages p WHERE p.comment_id = texto AND p.rev <> numero;
    IF pagina IS NULL THEN
        RETURN NULL;
    END IF;
    SELECT r.slug INTO vieja FROM wiki_revisions r WHERE r.page_id = pagina AND r.rev = numero;
    IF TG_OP = 'DELETE' AND NOT EXISTS (SELECT 1 FROM conv_revisions v WHERE v.comment_id = texto AND v.rev = numero) THEN
        DELETE FROM wiki_revisions WHERE page_id = pagina AND rev = numero; -- la poda no deja filas
    ELSE
        UPDATE wiki_revisions SET title = '', slug = '', note = '' WHERE page_id = pagina AND rev = numero;
    END IF;
    DELETE FROM wiki_aliases a WHERE a.page_id = pagina AND a.slug = vieja
        AND NOT EXISTS (SELECT 1 FROM wiki_revisions r WHERE r.page_id = pagina AND r.slug = vieja);
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_wiki_purga_pagina() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    pagina uuid;
BEGIN
    SELECT p.id INTO pagina FROM wiki_pages p WHERE p.comment_id = NEW.id;
    IF pagina IS NULL THEN
        RETURN NEW;
    END IF;
    UPDATE wiki_revisions SET title = '', slug = '', note = '' WHERE page_id = pagina;
    DELETE FROM wiki_aliases WHERE page_id = pagina;
    -- De una página borrada no queda ni la fila: deja sitio en el tope.
    DELETE FROM wiki_pages WHERE id = pagina AND deleted_at IS NOT NULL;
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- jighub:compatible: solo actúa sobre páginas de la wiki, que la versión anterior no escribe
CREATE TRIGGER wiki_purga_version AFTER UPDATE OF purged_at ON conv_revisions
    FOR EACH ROW WHEN (NEW.purged_at IS NOT NULL) EXECUTE FUNCTION jighub_wiki_olvida_version();
-- jighub:compatible: solo actúa sobre páginas de la wiki, que la versión anterior no escribe
CREATE TRIGGER wiki_poda_version AFTER DELETE ON conv_revisions
    FOR EACH ROW EXECUTE FUNCTION jighub_wiki_olvida_version();
-- jighub:compatible: solo actúa sobre páginas de la wiki, que la versión anterior no escribe
CREATE TRIGGER wiki_purga_pagina AFTER UPDATE OF purged_at ON conv_comments
    FOR EACH ROW WHEN (NEW.purged_at IS NOT NULL AND NEW.subject_kind = 'wiki') EXECUTE FUNCTION jighub_wiki_purga_pagina();

-- +goose Down
DROP TRIGGER wiki_purga_pagina ON conv_comments;
DROP TRIGGER wiki_poda_version ON conv_revisions;
DROP TRIGGER wiki_purga_version ON conv_revisions;
DROP FUNCTION jighub_wiki_purga_pagina();
DROP FUNCTION jighub_wiki_olvida_version();
SELECT jighub_rls_quitar('wiki_images');
SELECT jighub_rls_quitar('wiki_aliases');
SELECT jighub_rls_quitar('wiki_revisions');
SELECT jighub_rls_quitar('wiki_pages');
SELECT jighub_rls_quitar('wiki_settings');
DROP TABLE wiki_images;
DROP TABLE wiki_aliases;
DROP TABLE wiki_revisions;
DROP TABLE wiki_pages;
DROP TABLE wiki_settings;
