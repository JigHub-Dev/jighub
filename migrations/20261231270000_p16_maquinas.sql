-- +goose Up
-- Entrar desde otra máquina y registrar runners (P16 de jig, §6.1 y §6.2; docs/CUENTAS-Y-PERMISOS.md «Máquinas conectadas»).
-- Las sesiones de una máquina son autorizaciones OAuth (oauth_grants) con la clave DPoP de la máquina; lo que se añade es el
-- código de dispositivo (RFC 8628) y el registro de runners.
--
-- Aislamiento (docs/diseno/RLS-INVENTARIO.md): device_codes y device_code_attempts son GLOBALES (una petición de entrada no es de
-- ninguna organización hasta que una persona la aprueba); runners y runner_projects son DE ORGANIZACIÓN.

-- Los clientes propios de jig: públicos, sin dueño y sin direcciones de retorno (no usan el flujo de código).
ALTER TABLE oauth_apps ADD COLUMN builtin boolean NOT NULL DEFAULT false;
ALTER TABLE oauth_apps DROP CONSTRAINT oauth_apps_owner;
-- jighub:compatible: admite todo lo que admitía la anterior (con builtin falso es la misma regla) y la tabla es pequeña
ALTER TABLE oauth_apps ADD CONSTRAINT oauth_apps_owner CHECK (
    ((builtin OR dynamic) AND NOT (builtin AND dynamic) AND owner_user_id IS NULL AND owner_org_id IS NULL AND NOT confidential)
    OR (NOT builtin AND NOT dynamic AND num_nonnulls(owner_user_id, owner_org_id) = 1));
ALTER TABLE oauth_apps DROP CONSTRAINT oauth_apps_redirects;
-- jighub:compatible: con builtin falso sigue pidiendo de 1 a 10, como la anterior; la tabla es pequeña
ALTER TABLE oauth_apps ADD CONSTRAINT oauth_apps_redirects CHECK (cardinality(redirect_uris) <= 10 AND (builtin OR cardinality(redirect_uris) >= 1));

INSERT INTO oauth_apps (client_id, name, builtin, confidential, redirect_uris, scopes) VALUES
    ('jig', 'jig en otra máquina', true, false, '{}', '{project.read,project.comment,project.land}'),
    ('jig-runner', 'Runner de jig', true, false, '{}', '{run}');

-- Un runner: una máquina que verifica. Es de una organización y de una persona (su dueña); su clave pública es la de DPoP y la que
-- firmará los resultados.
CREATE TABLE runners (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id         uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    owner_user_id  uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    name           text NOT NULL,
    jkt            text NOT NULL,
    public_jwk     jsonb NOT NULL,
    machine_os     text NOT NULL DEFAULT '',
    created_at     timestamptz NOT NULL DEFAULT now(),
    last_seen_at   timestamptz,
    last_seen_ip   text NOT NULL DEFAULT '',
    revoked_at     timestamptz,
    revoked_by     uuid REFERENCES users (id) ON DELETE SET NULL,
    revoked_reason text NOT NULL DEFAULT '',
    UNIQUE (id, org_id)
);
CREATE UNIQUE INDEX runners_name_idx ON runners (org_id, lower(name)) WHERE revoked_at IS NULL;
CREATE INDEX runners_owner_idx ON runners (owner_user_id) WHERE revoked_at IS NULL;

-- Proyectos que un runner puede probar. La clave compuesta impide asignar un proyecto de otra organización.
CREATE TABLE runner_projects (
    runner_id  uuid NOT NULL,
    project_id uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    org_id     uuid,
    added_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    added_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (runner_id, project_id),
    FOREIGN KEY (runner_id, org_id) REFERENCES runners (id, org_id) ON DELETE CASCADE
);
CREATE INDEX runner_projects_project_idx ON runner_projects (project_id);

SELECT jighub_rls_aplicar('runners', NULL, NULL, 'estricta');
SELECT jighub_rls_aplicar('runner_projects', 'project_id', 'projects', 'estricta');

-- La sesión de una máquina es una autorización con `jkt` (la clave que hay que demostrar en cada refresco). `user_id` es la cuenta
-- en cuyo nombre actúa (una persona o un agente; en un runner, su dueña) y `approved_by` la persona que la aprobó.
ALTER TABLE oauth_grants
    ADD COLUMN jkt         text NOT NULL DEFAULT '',
    ADD COLUMN approved_by uuid REFERENCES users (id) ON DELETE CASCADE,
    ADD COLUMN machine     text NOT NULL DEFAULT '',
    ADD COLUMN machine_os  text NOT NULL DEFAULT '',
    ADD COLUMN runner_id   uuid REFERENCES runners (id) ON DELETE CASCADE;
CREATE INDEX oauth_grants_approver_idx ON oauth_grants (approved_by) WHERE revoked_at IS NULL AND jkt <> '';
CREATE INDEX oauth_grants_runner_idx ON oauth_grants (runner_id) WHERE runner_id IS NOT NULL;

-- Peticiones de entrada de una máquina (RFC 8628). Del código de dispositivo y del código que escribe la persona solo se guarda el
-- SHA-256.
CREATE TABLE device_codes (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    device_hash  bytea NOT NULL UNIQUE,
    user_hash    bytea NOT NULL UNIQUE,
    app_id       uuid NOT NULL REFERENCES oauth_apps (id) ON DELETE CASCADE,
    jkt          text NOT NULL,
    public_jwk   jsonb NOT NULL,
    machine      text NOT NULL DEFAULT '',
    machine_os   text NOT NULL DEFAULT '',
    agent_hint   text NOT NULL DEFAULT '',
    ip           text NOT NULL,
    user_agent   text NOT NULL DEFAULT '',
    audience     text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz NOT NULL,
    interval_s   integer NOT NULL,
    last_poll_at timestamptz,
    state        text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'approved', 'denied', 'redeemed')),
    decided_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    grant_id     uuid REFERENCES oauth_grants (id) ON DELETE CASCADE
);
CREATE INDEX device_codes_expires_idx ON device_codes (expires_at);
CREATE INDEX device_codes_ip_idx ON device_codes (ip) WHERE state = 'pending';

-- Intentos de acertar un código, por cuenta («u:<uuid>») y por dirección («ip:<ip>»), en ventanas fijas. En la base para que el
-- tope valga entre réplicas.
CREATE TABLE device_code_attempts (
    key          text NOT NULL,
    window_start timestamptz NOT NULL,
    attempts     integer NOT NULL,
    PRIMARY KEY (key, window_start)
);

-- +goose Down
DROP TABLE device_code_attempts;
DROP TABLE device_codes;
DELETE FROM oauth_grants WHERE jkt <> '';
ALTER TABLE oauth_grants DROP COLUMN jkt, DROP COLUMN approved_by, DROP COLUMN machine, DROP COLUMN machine_os, DROP COLUMN runner_id;
SELECT jighub_rls_quitar('runner_projects');
SELECT jighub_rls_quitar('runners');
DROP TABLE runner_projects;
DROP TABLE runners;
DELETE FROM oauth_apps WHERE builtin;
ALTER TABLE oauth_apps DROP CONSTRAINT oauth_apps_redirects;
ALTER TABLE oauth_apps ADD CONSTRAINT oauth_apps_redirects CHECK (cardinality(redirect_uris) BETWEEN 1 AND 10);
ALTER TABLE oauth_apps DROP CONSTRAINT oauth_apps_owner;
ALTER TABLE oauth_apps ADD CONSTRAINT oauth_apps_owner CHECK (
    (dynamic AND owner_user_id IS NULL AND owner_org_id IS NULL AND NOT confidential)
    OR (NOT dynamic AND num_nonnulls(owner_user_id, owner_org_id) = 1));
ALTER TABLE oauth_apps DROP COLUMN builtin;
