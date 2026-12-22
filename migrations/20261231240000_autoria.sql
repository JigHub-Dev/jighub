-- +goose Up
-- Autoría por identidad de cuenta (docs/CUENTAS-Y-PERMISOS.md, «Autoría de los cambios»). jig guarda nombres como texto; jighub guarda el id de la cuenta y solo enlaza
-- cuando hay una prueba: lo registró él, el token verificado, un vínculo explícito o un correo verificado. Nunca por parecido.

-- Quién tuvo cada nombre de usuario y cuándo: un nombre liberado no hereda lo de su dueña anterior. Tabla global, como users.
CREATE TABLE user_handles (
    id      bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    handle  text NOT NULL,
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    desde   timestamptz NOT NULL,
    hasta   timestamptz
);
CREATE INDEX user_handles_handle_idx ON user_handles (handle, desde);
CREATE UNIQUE INDEX user_handles_actual_key ON user_handles (user_id) WHERE hasta IS NULL;
INSERT INTO user_handles (handle, user_id, desde) SELECT handle, id, created_at FROM users;

-- +goose StatementBegin
CREATE FUNCTION jighub_historial_de_nombre() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'INSERT' THEN
        INSERT INTO user_handles (handle, user_id, desde) VALUES (NEW.handle, NEW.id, NEW.created_at);
    ELSIF NEW.handle IS DISTINCT FROM OLD.handle THEN
        UPDATE user_handles SET hasta = clock_timestamp() WHERE user_id = NEW.id AND hasta IS NULL;
        INSERT INTO user_handles (handle, user_id, desde) VALUES (NEW.handle, NEW.id, clock_timestamp());
    END IF;
    RETURN NEW;
END $$;
-- +goose StatementEnd
CREATE TRIGGER users_historial_de_nombre AFTER INSERT OR UPDATE OF handle ON users
    FOR EACH ROW EXECUTE FUNCTION jighub_historial_de_nombre();

-- Lo que jighub sabe de un @N porque pasó por él ('jighub') o porque entró con un token suyo que jig verificó ('token').
-- trunk '' es principal.
CREATE TABLE change_authorship (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    trunk      text NOT NULL DEFAULT '',
    tx         bigint NOT NULL CHECK (tx > 0),
    author_id  uuid REFERENCES users (id) ON DELETE SET NULL,
    merger_id  uuid REFERENCES users (id) ON DELETE SET NULL,
    source     text NOT NULL CHECK (source IN ('jighub', 'token')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, trunk, tx)
);
CREATE INDEX change_authorship_author_idx ON change_authorship (author_id) WHERE author_id IS NOT NULL;
SELECT jighub_rls_aplicar('change_authorship', 'project_id', 'projects', 'estricta');

-- Vínculo explícito entre un nombre que se usa en jig (un agente local que entra por socket) y una cuenta, por organización.
CREATE TABLE jig_name_links (
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name       text NOT NULL,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, name),
    CONSTRAINT jig_name_links_name CHECK (name ~ '^[a-z0-9][a-z0-9._-]{0,63}$')
);
CREATE INDEX jig_name_links_user_idx ON jig_name_links (user_id);
SELECT jighub_rls_aplicar('jig_name_links', NULL, NULL, 'estricta');

-- Correo del autor de git de cada @N importado. La cuenta no se guarda: se calcula al leer con los correos verificados.
CREATE TABLE imported_authors (
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tx         bigint NOT NULL CHECK (tx > 0),
    email      text NOT NULL,
    PRIMARY KEY (project_id, tx)
);
CREATE INDEX imported_authors_email_idx ON imported_authors (email);
SELECT jighub_rls_aplicar('imported_authors', 'project_id', 'projects', 'estricta');

-- «Los cambios de este correo no son míos»: de la persona, no de una organización.
CREATE TABLE email_authorship_optouts (
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    email      text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, email)
);

-- La autoría que vale de cada @N de principal, por orden de prueba. Es la única fuente de «de quién es este cambio»: perfil,
-- actividad, estadísticas y avisos leen de aquí, nunca comparan el nombre que declara jig con el de una cuenta.
-- Un cambio traído de git (source_commits, o el agente «git») nunca se enlaza por nombre ni por token: solo por correo.
CREATE VIEW change_authors WITH (security_invoker = true) AS
SELECT t.project_id, t.tx, a.author_id, a.merger_id, a.source
FROM trunk_index t
JOIN projects p ON p.id = t.project_id
CROSS JOIN LATERAL (
    SELECT s.author_id, s.merger_id, s.source
    FROM (
        SELECT c.author_id, c.merger_id, 'jighub'::text AS source, 1 AS prio
        FROM change_authorship c
        WHERE c.project_id = t.project_id AND c.trunk = '' AND c.tx = t.tx AND c.source = 'jighub' AND c.author_id IS NOT NULL
        UNION ALL
        SELECT pr.author_id, pr.merged_by_id, 'propuesta', 2
        FROM proposals pr
        WHERE pr.project_id = t.project_id AND pr.merged_tx = t.tx AND pr.author_id IS NOT NULL
        UNION ALL
        SELECT c.author_id, c.merger_id, 'token', 3
        FROM change_authorship c
        WHERE c.project_id = t.project_id AND c.trunk = '' AND c.tx = t.tx AND c.source = 'token' AND c.author_id IS NOT NULL
        UNION ALL
        SELECT l.user_id, NULL::uuid, 'nombre', CASE WHEN l.name = lower(split_part(t.agent, '/', 1)) THEN 4 ELSE 5 END
        FROM jig_name_links l
        WHERE l.org_id = p.org_id AND l.name IN (lower(split_part(t.agent, '/', 1)), lower(coalesce(t.human, '')))
          AND t.kind = 'land' AND t.agent <> 'git'
          AND NOT EXISTS (SELECT 1 FROM source_commits sc WHERE sc.project_id = t.project_id AND sc.tx = t.tx)
        UNION ALL
        SELECT m.user_id, NULL::uuid, 'correo', 6
        FROM imported_authors ia
        CROSS JOIN LATERAL (
            SELECT i.user_id FROM identities i
            WHERE lower(i.email) = ia.email AND i.email_verified ORDER BY i.created_at LIMIT 1
        ) m
        WHERE ia.project_id = t.project_id AND ia.tx = t.tx
          AND NOT EXISTS (SELECT 1 FROM email_authorship_optouts o WHERE o.user_id = m.user_id AND o.email = ia.email)
    ) s
    ORDER BY s.prio LIMIT 1
) a;

-- +goose Down
DROP VIEW change_authors;
DROP TABLE email_authorship_optouts;
SELECT jighub_rls_quitar('imported_authors');
DROP TABLE imported_authors;
SELECT jighub_rls_quitar('jig_name_links');
DROP TABLE jig_name_links;
SELECT jighub_rls_quitar('change_authorship');
DROP TABLE change_authorship;
DROP TRIGGER users_historial_de_nombre ON users;
DROP FUNCTION jighub_historial_de_nombre();
DROP TABLE user_handles;
