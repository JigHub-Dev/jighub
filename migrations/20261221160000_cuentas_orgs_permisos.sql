-- +goose Up
-- Cuentas, organizaciones y permisos: agentes con responsable, roles de cuatro niveles, equipos, accesos por proyecto,
-- identidades externas (GitHub, Google), tokens de grano fino, claves de firma, invitaciones y auditoría de solo escritura.
-- Escala de roles (misma en la organización y en el proyecto): reader < contributor < maintainer < owner.

-- ---- usuarios: personas y agentes ----
ALTER TABLE users
    ADD COLUMN kind                text NOT NULL DEFAULT 'person' CHECK (kind IN ('person', 'agent')),
    ADD COLUMN responsible_user_id uuid REFERENCES users (id) ON DELETE RESTRICT,
    ADD COLUMN responsible_org_id  uuid REFERENCES organizations (id) ON DELETE RESTRICT,
    ADD COLUMN email               text,
    ADD COLUMN bio                 text NOT NULL DEFAULT '',
    ADD COLUMN avatar_url          text NOT NULL DEFAULT '',
    ADD COLUMN disabled_at         timestamptz,
    ADD COLUMN is_instance_admin   boolean NOT NULL DEFAULT false,
    ADD COLUMN created_by          uuid REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN updated_at          timestamptz NOT NULL DEFAULT now();
-- Un agente siempre cuelga de un responsable (una persona o una organización); una persona, de nadie.
ALTER TABLE users ADD CONSTRAINT users_responsible_shape CHECK (
    (kind = 'person' AND responsible_user_id IS NULL AND responsible_org_id IS NULL)
    OR (kind = 'agent' AND num_nonnulls(responsible_user_id, responsible_org_id) = 1));
CREATE INDEX users_responsible_user_idx ON users (responsible_user_id) WHERE responsible_user_id IS NOT NULL;
CREATE INDEX users_responsible_org_idx ON users (responsible_org_id) WHERE responsible_org_id IS NOT NULL;
-- El primer usuario (el dueño de la instalación) es administrador de la instalación.
UPDATE users SET is_instance_admin = true WHERE id = (SELECT id FROM users ORDER BY created_at LIMIT 1);

-- ---- organizaciones: los cuatro roles ----
ALTER TABLE org_members DROP CONSTRAINT org_members_role_check;
UPDATE org_members SET role = 'contributor' WHERE role = 'member';
ALTER TABLE org_members ADD CONSTRAINT org_members_role_check CHECK (role IN ('reader', 'contributor', 'maintainer', 'owner'));
CREATE INDEX org_members_user_idx ON org_members (user_id);

-- ---- visibilidad de proyectos: público, interno (toda la organización) o privado ----
ALTER TABLE projects DROP CONSTRAINT projects_visibility_check;
ALTER TABLE projects ADD CONSTRAINT projects_visibility_check CHECK (visibility IN ('private', 'internal', 'public'));
ALTER TABLE projects ADD COLUMN created_by uuid REFERENCES users (id) ON DELETE SET NULL;
ALTER TABLE projects ADD CONSTRAINT projects_id_org_key UNIQUE (id, org_id);

-- ---- equipos ----
CREATE TABLE teams (
    id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id      uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    slug        text NOT NULL,
    name        text NOT NULL,
    description text NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT teams_slug_format CHECK (slug ~ '^[a-z0-9][a-z0-9-]{0,38}$'),
    CONSTRAINT teams_id_org_key UNIQUE (id, org_id)
);
CREATE UNIQUE INDEX teams_org_slug_key ON teams (org_id, slug);

CREATE TABLE team_members (
    team_id    uuid NOT NULL,
    org_id     uuid NOT NULL,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (team_id, user_id),
    FOREIGN KEY (team_id, org_id) REFERENCES teams (id, org_id) ON DELETE CASCADE
);
CREATE INDEX team_members_user_idx ON team_members (user_id);

-- ---- acceso por proyecto: a una persona, a un agente o a un equipo (colaboradores externos incluidos) ----
CREATE TABLE project_roles (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     uuid NOT NULL,
    project_id uuid NOT NULL,
    user_id    uuid REFERENCES users (id) ON DELETE CASCADE,
    team_id    uuid,
    role       text NOT NULL CHECK (role IN ('reader', 'contributor', 'maintainer', 'owner')),
    created_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (project_id, org_id) REFERENCES projects (id, org_id) ON DELETE CASCADE,
    FOREIGN KEY (team_id, org_id) REFERENCES teams (id, org_id) ON DELETE CASCADE,
    CONSTRAINT project_roles_one_subject CHECK (num_nonnulls(user_id, team_id) = 1)
);
CREATE UNIQUE INDEX project_roles_user_key ON project_roles (project_id, user_id) WHERE user_id IS NOT NULL;
CREATE UNIQUE INDEX project_roles_team_key ON project_roles (project_id, team_id) WHERE team_id IS NOT NULL;
CREATE INDEX project_roles_user_idx ON project_roles (user_id) WHERE user_id IS NOT NULL;

-- ---- invitaciones a una organización (enlace de un solo uso; el valor solo se guarda como SHA-256) ----
CREATE TABLE org_invitations (
    id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    role       text NOT NULL CHECK (role IN ('reader', 'contributor', 'maintainer')),
    note       text NOT NULL DEFAULT '',
    token_hash bytea NOT NULL UNIQUE,
    created_by uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    used_at    timestamptz,
    used_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    revoked_at timestamptz
);
CREATE INDEX org_invitations_org_idx ON org_invitations (org_id);

-- ---- formas de entrada vinculadas a una cuenta (además de las passkeys) ----
CREATE TABLE identities (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id        uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider       text NOT NULL,
    subject        text NOT NULL,
    login          text NOT NULL DEFAULT '',
    email          text,
    email_verified boolean NOT NULL DEFAULT false,
    display_name   text NOT NULL DEFAULT '',
    avatar_url     text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    last_login_at  timestamptz
);
CREATE UNIQUE INDEX identities_provider_subject_key ON identities (provider, subject);
CREATE INDEX identities_user_idx ON identities (user_id);

ALTER TABLE auth_ceremonies DROP CONSTRAINT auth_ceremonies_kind_check;
ALTER TABLE auth_ceremonies ADD CONSTRAINT auth_ceremonies_kind_check
    CHECK (kind IN ('registro', 'entrada', 'recuperacion', 'oauth', 'agregar-passkey', 'registro-invitado'));

-- ---- tokens de grano fino (personas y agentes). Solo se guarda el SHA-256 ----
CREATE TABLE api_tokens (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name         text NOT NULL,
    prefix       text NOT NULL,
    token_hash   bytea NOT NULL UNIQUE,
    permissions  text[] NOT NULL,
    project_ids  uuid[],
    created_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    last_used_at timestamptz,
    last_used_ip text,
    revoked_at   timestamptz,
    revoked_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    rotated_from uuid REFERENCES api_tokens (id) ON DELETE SET NULL,
    CONSTRAINT api_tokens_permissions_nonempty CHECK (cardinality(permissions) > 0)
);
CREATE INDEX api_tokens_user_idx ON api_tokens (user_id);

-- ---- claves de firma de los tokens hacia jigd (Ed25519). La privada va cifrada con la clave de la instalación ----
CREATE TABLE signing_keys (
    kid             text PRIMARY KEY,
    alg             text NOT NULL,
    public_key      bytea NOT NULL,
    private_wrapped bytea NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    retire_at       timestamptz,
    drop_at         timestamptz
);

-- ---- auditoría de accesos: solo se escribe; particionada por mes ----
CREATE TABLE audit_events (
    id            bigint GENERATED ALWAYS AS IDENTITY,
    at            timestamptz NOT NULL DEFAULT now(),
    org_id        uuid,
    actor_id      uuid,
    actor_kind    text NOT NULL DEFAULT 'person',
    on_behalf_of  uuid,
    action        text NOT NULL,
    resource_kind text NOT NULL DEFAULT '',
    resource_id   text NOT NULL DEFAULT '',
    result        text NOT NULL DEFAULT 'ok' CHECK (result IN ('ok', 'denied', 'error')),
    ip            text NOT NULL DEFAULT '',
    token_id      uuid,
    detail        jsonb NOT NULL DEFAULT '{}',
    PRIMARY KEY (id, at)
) PARTITION BY RANGE (at);
CREATE INDEX audit_events_org_idx ON audit_events (org_id, at DESC);
CREATE INDEX audit_events_actor_idx ON audit_events (actor_id, at DESC);
CREATE INDEX audit_events_action_idx ON audit_events (action, at DESC);

CREATE TABLE audit_events_default PARTITION OF audit_events DEFAULT;

-- Crea la partición del mes que contiene `m` si falta (la usa el servidor al arrancar y cada día).
-- +goose StatementBegin
CREATE FUNCTION jighub_audit_ensure_partition(m date) RETURNS void LANGUAGE plpgsql AS $$
DECLARE
    first_day date := date_trunc('month', m)::date;
    part text := 'audit_events_' || to_char(first_day, 'YYYY_MM');
BEGIN
    IF to_regclass(part) IS NULL THEN
        EXECUTE format('CREATE TABLE %I PARTITION OF audit_events FOR VALUES FROM (%L) TO (%L)',
                       part, first_day, (first_day + interval '1 month')::date);
    END IF;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
DO $$
DECLARE i int;
BEGIN
    FOR i IN 0..2 LOOP
        PERFORM jighub_audit_ensure_partition((date_trunc('month', now()) + make_interval(months => i))::date);
    END LOOP;
END $$;
-- +goose StatementEnd

-- Solo escritura: ni UPDATE, ni DELETE, ni TRUNCATE (también en cada partición).
-- +goose StatementBegin
CREATE FUNCTION jighub_audit_inmutable() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit_events es de solo escritura (%)', TG_OP USING ERRCODE = 'insufficient_privilege';
END $$;
-- +goose StatementEnd
CREATE TRIGGER audit_events_sin_cambios BEFORE UPDATE OR DELETE ON audit_events
    FOR EACH ROW EXECUTE FUNCTION jighub_audit_inmutable();
CREATE TRIGGER audit_events_sin_truncate BEFORE TRUNCATE ON audit_events
    FOR EACH STATEMENT EXECUTE FUNCTION jighub_audit_inmutable();

-- ---- Row Level Security por organización, lista para el modo cloud ----
-- Se activa con `jighub.rls = 'on'` (por rol: ALTER ROLE jighub_app SET jighub.rls = 'on'); cada transacción fija
-- `jighub.org_id` (ver store.WithOrg). Con la opción apagada (modo single) las políticas no filtran nada.
-- +goose StatementBegin
CREATE FUNCTION jighub_rls_ok(row_org uuid) RETURNS boolean LANGUAGE sql STABLE AS $$
    SELECT coalesce(current_setting('jighub.rls', true), 'off') <> 'on'
        OR row_org = nullif(current_setting('jighub.org_id', true), '')::uuid
$$;
-- +goose StatementEnd
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['org_members', 'projects', 'teams', 'team_members', 'project_roles', 'org_invitations', 'audit_events']
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY aislada_por_org ON %I USING (jighub_rls_ok(org_id)) WITH CHECK (jighub_rls_ok(org_id))', t);
    END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE audit_events;
DROP FUNCTION jighub_audit_ensure_partition(date);
DROP FUNCTION jighub_audit_inmutable();
DROP TABLE signing_keys;
DROP TABLE api_tokens;
DELETE FROM auth_ceremonies WHERE kind IN ('oauth', 'agregar-passkey', 'registro-invitado');
ALTER TABLE auth_ceremonies DROP CONSTRAINT auth_ceremonies_kind_check;
ALTER TABLE auth_ceremonies ADD CONSTRAINT auth_ceremonies_kind_check CHECK (kind IN ('registro', 'entrada', 'recuperacion'));
DROP TABLE identities;
DROP TABLE org_invitations;
DROP TABLE project_roles;
DROP TABLE team_members;
DROP TABLE teams;
ALTER TABLE projects DROP CONSTRAINT projects_id_org_key;
ALTER TABLE projects DROP COLUMN created_by;
UPDATE projects SET visibility = 'private' WHERE visibility = 'internal';
ALTER TABLE projects DROP CONSTRAINT projects_visibility_check;
ALTER TABLE projects ADD CONSTRAINT projects_visibility_check CHECK (visibility IN ('private', 'public'));
DROP POLICY aislada_por_org ON org_members;
DROP POLICY aislada_por_org ON projects;
DROP FUNCTION jighub_rls_ok(uuid);
DROP INDEX org_members_user_idx;
ALTER TABLE org_members DROP CONSTRAINT org_members_role_check;
UPDATE org_members SET role = 'member' WHERE role <> 'owner';
ALTER TABLE org_members ADD CONSTRAINT org_members_role_check CHECK (role IN ('owner', 'member'));
ALTER TABLE users DROP CONSTRAINT users_responsible_shape;
ALTER TABLE users
    DROP COLUMN updated_at, DROP COLUMN created_by, DROP COLUMN is_instance_admin, DROP COLUMN disabled_at,
    DROP COLUMN avatar_url, DROP COLUMN bio, DROP COLUMN email, DROP COLUMN responsible_org_id,
    DROP COLUMN responsible_user_id, DROP COLUMN kind;
