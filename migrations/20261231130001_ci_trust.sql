-- +goose Up
-- Identidad de CI como identidad de carga de trabajo: un trabajo de CI (GitHub Actions, GitLab CI…) presenta su token OIDC y
-- recibe un token corto de jighub como un agente, sin guardar ningún secreto. Cada política dice qué emisor, qué audiencia y qué
-- claims valen, a qué agente se mapea y qué alcance máximo y duración tiene el token resultante. Detalle: docs/CUENTAS-Y-PERMISOS.md,
-- «Identidad de CI», y docs/DECISIONES.md.

-- Políticas de confianza. Una política con project_id vale solo para ese proyecto; sin él, para los proyectos de la organización.
--  * conditions: objeto {claim: [patrones]}. `sub` es obligatorio. Dentro de un claim, los patrones son alternativas (O); entre
--    claims, todos deben cumplirse (Y). Un patrón es un texto exacto o un prefijo seguro que acaba en «*» (internal/citrust).
--  * permissions: subconjunto de project.read, project.comment, project.propose, project.land y project.checks; nunca approve ni settings.
--  * ttl_seconds: vida del token de jighub. Hasta 300 s: es lo que jigd admite (exp − iat ≤ 300, docs/PETICIONES-A-JIG.md A1).
CREATE TABLE trust_policies (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id       uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    project_id   uuid,
    name         text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80),
    issuer       text NOT NULL CHECK (char_length(issuer) BETWEEN 8 AND 2048),
    audience     text NOT NULL CHECK (char_length(audience) BETWEEN 1 AND 512),
    conditions   jsonb NOT NULL,
    agent_id     uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    permissions  text[] NOT NULL,
    ttl_seconds  integer NOT NULL DEFAULT 300 CHECK (ttl_seconds BETWEEN 60 AND 300),
    enabled      boolean NOT NULL DEFAULT true,
    created_by   uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    FOREIGN KEY (project_id, org_id) REFERENCES projects (id, org_id) ON DELETE CASCADE,
    CONSTRAINT trust_policies_conditions_shape CHECK (jsonb_typeof(conditions) = 'object' AND conditions ? 'sub'),
    CONSTRAINT trust_policies_permissions_known CHECK (
        cardinality(permissions) BETWEEN 1 AND 5
        AND permissions <@ ARRAY['project.read', 'project.comment', 'project.propose', 'project.land', 'project.checks']::text[]),
    CONSTRAINT trust_policies_name_key UNIQUE (org_id, name)
);
CREATE INDEX trust_policies_issuer_idx ON trust_policies (issuer) WHERE enabled;
CREATE INDEX trust_policies_org_idx ON trust_policies (org_id, created_at DESC);
CREATE INDEX trust_policies_agent_idx ON trust_policies (agent_id);

-- `jti` ya usados: un token de CI se cambia una sola vez (anti-replay también con varias réplicas: la clave primaria es la que
-- decide). Se guarda hasta que vence el token del emisor; un barrido periódico borra lo vencido.
CREATE TABLE trust_token_uses (
    issuer     text NOT NULL,
    jti        text NOT NULL,
    org_id     uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    policy_id  uuid REFERENCES trust_policies (id) ON DELETE SET NULL,
    used_at    timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (issuer, jti)
);
CREATE INDEX trust_token_uses_expires_idx ON trust_token_uses (expires_at);

SELECT jighub_rls_aplicar('trust_policies', NULL, NULL, 'estricta');
SELECT jighub_rls_aplicar('trust_token_uses', NULL, NULL, 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('trust_token_uses');
SELECT jighub_rls_quitar('trust_policies');
DROP TABLE IF EXISTS trust_token_uses;
DROP TABLE IF EXISTS trust_policies;
