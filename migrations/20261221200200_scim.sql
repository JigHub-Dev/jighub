-- +goose Up
-- Aprovisionamiento SCIM 2.0 (RFC 7643 y 7644) por organización: tokens propios y enlace entre lo que el proveedor de
-- identidad conoce (externalId) y lo que jighub guarda (cuentas y equipos). El token SCIM solo sirve en /scim/v2/{org}/.

-- Tokens SCIM. Solo se guarda el SHA-256 (jh_scim_ + 40 alfanuméricos); siempre vencen (90 días como máximo, lo exige el código).
CREATE TABLE scim_tokens (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id       uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name         text NOT NULL,
    token_hash   bytea NOT NULL UNIQUE,
    -- Rol de organización que reciben las cuentas que SCIM suma sin pedir uno. Nunca owner.
    default_role text NOT NULL DEFAULT 'contributor' CHECK (default_role IN ('reader', 'contributor', 'maintainer')),
    created_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    last_used_at timestamptz,
    last_used_ip text,
    revoked_at   timestamptz,
    revoked_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    CONSTRAINT scim_tokens_expires_after_created CHECK (expires_at > created_at)
);
CREATE INDEX scim_tokens_org_idx ON scim_tokens (org_id, created_at DESC);

-- Enlace con el proveedor de identidad. Una fila por cuenta o equipo que SCIM conoce en esa organización.
--  * user_name: el userName que mandó el proveedor, en minúsculas (el filtro `userName eq` busca aquí).
--  * active/stored_role: una persona desactivada por SCIM deja de ser miembro (se borra su fila de org_members, sin tocar la
--    cuenta ni sus datos); aquí queda el rol que tenía para devolvérselo si el proveedor la reactiva.
--  * scim_created: SCIM creó la cuenta; solo entonces puede cambiarle el nombre y el correo. Una cuenta que ya existía
--    solo se enlaza: su perfil es de su dueña.
CREATE TABLE scim_resources (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id       uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('user', 'group')),
    user_id      uuid REFERENCES users (id) ON DELETE CASCADE,
    team_id      uuid,
    external_id  text,
    user_name    text,
    active       boolean NOT NULL DEFAULT true,
    stored_role  text CHECK (stored_role IN ('reader', 'contributor', 'maintainer')),
    scim_created boolean NOT NULL DEFAULT false,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (team_id, org_id) REFERENCES teams (id, org_id) ON DELETE CASCADE,
    CONSTRAINT scim_resources_shape CHECK (
        (kind = 'user' AND user_id IS NOT NULL AND team_id IS NULL AND user_name IS NOT NULL)
        OR (kind = 'group' AND team_id IS NOT NULL AND user_id IS NULL AND user_name IS NULL)),
    CONSTRAINT scim_resources_user_key UNIQUE (org_id, user_id),
    CONSTRAINT scim_resources_team_key UNIQUE (org_id, team_id),
    CONSTRAINT scim_resources_external_key UNIQUE (org_id, kind, external_id),
    CONSTRAINT scim_resources_user_name_key UNIQUE (org_id, user_name)
);

-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['scim_tokens', 'scim_resources']
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY aislada_por_org ON %I USING (jighub_rls_ok(org_id)) WITH CHECK (jighub_rls_ok(org_id))', t);
    END LOOP;
END $$;
-- +goose StatementEnd

-- +goose Down
DROP TABLE scim_resources;
DROP TABLE scim_tokens;
