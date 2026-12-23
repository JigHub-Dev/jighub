-- +goose Up
-- Aviso de una organización para sus miembros: un texto corto con fecha de fin, como el de la instalación. Hay uno por
-- organización como mucho. Publicarlo por jh, la API o MCP pide `org.announce`, marcado; ninguna sesión ni token dados antes
-- lo ganan.
CREATE TABLE org_announcements (
    org_id    uuid        PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    id        uuid        NOT NULL DEFAULT gen_random_uuid(),
    body      text        NOT NULL CHECK (body <> '' AND char_length(body) <= 300),
    starts_at timestamptz NOT NULL,
    ends_at   timestamptz NOT NULL,
    CHECK (ends_at > starts_at)
);
SELECT jighub_rls_aplicar('org_announcements', NULL, NULL, 'estricta');

-- jighub:compatible: solo amplía lo que el programa de terminal puede pedir
UPDATE oauth_apps SET scopes = scopes || ARRAY['org.announce']
WHERE client_id = 'jighub-terminal' AND NOT 'org.announce' = ANY(scopes);

-- +goose Down
UPDATE oauth_apps SET scopes = ARRAY(SELECT s FROM unnest(scopes) s WHERE s <> 'org.announce')
WHERE client_id = 'jighub-terminal';
SELECT jighub_rls_quitar('org_announcements');
DROP TABLE org_announcements;
