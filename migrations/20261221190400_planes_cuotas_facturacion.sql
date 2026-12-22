-- +goose Up
-- Planes, cuotas por organización y facturación simulada (modo de prueba: no se cobra nada).
-- `plans` es el catálogo de la instalación (no es de ninguna organización); lo demás lleva org_id y la política de aislamiento.
-- En un límite, NULL significa «ilimitado».

CREATE TABLE plans (
    key                   text PRIMARY KEY,
    name                  text NOT NULL,
    description           text NOT NULL DEFAULT '',
    monthly_cents         integer NOT NULL CHECK (monthly_cents >= 0),
    currency              text NOT NULL DEFAULT 'USD' CHECK (currency ~ '^[A-Z]{3}$'),
    trial_days            integer NOT NULL DEFAULT 0 CHECK (trial_days >= 0),
    limit_members         integer CHECK (limit_members >= 0),
    limit_projects        integer CHECK (limit_projects >= 0),
    limit_agents          integer CHECK (limit_agents >= 0),
    limit_tokens_per_user integer CHECK (limit_tokens_per_user >= 0),
    limit_storage_mb      integer CHECK (limit_storage_mb >= 0),
    limit_audit_days      integer CHECK (limit_audit_days >= 0),
    -- offered: se muestra en la comparativa de planes y se puede elegir. `autoalojado` es el de las instalaciones del modo single.
    offered               boolean NOT NULL DEFAULT true,
    position              integer NOT NULL DEFAULT 0,
    created_at            timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT plans_key_format CHECK (key ~ '^[a-z][a-z0-9-]{1,30}$')
);

INSERT INTO plans (key, name, description, monthly_cents, trial_days, limit_members, limit_projects, limit_agents, limit_tokens_per_user, limit_storage_mb, limit_audit_days, offered, position) VALUES
    ('gratis',      'Gratis',      'Para probar jig con un equipo pequeño.',                     0,     0,  5,    3,    3,    5,   500,    30,   true,  1),
    ('equipo',      'Equipo',      'Para un equipo que trabaja con jig a diario.',               1500,  14, 25,   25,   25,   20,  10240,  180,  true,  2),
    ('empresa',     'Empresa',     'Para una empresa con muchos proyectos y agentes.',           9900,  14, 250,  NULL, 250,  100, 102400, 730,  true,  3),
    ('autoalojado', 'Autoalojado', 'Instalación propia de una empresa: sin límites de plan.',    0,     0,  NULL, NULL, NULL, NULL, NULL,  NULL, false, 4);

-- Una suscripción por organización. Sin vencimiento (current_period_end NULL) en los planes que no cobran.
-- invoice_seq es el contador de facturas de la organización: se incrementa bajo el bloqueo de esta fila, así que la numeración no tiene huecos.
-- payment_method es la clave de un método de prueba (nunca un número de tarjeta).
CREATE TABLE org_subscriptions (
    org_id               uuid PRIMARY KEY REFERENCES organizations (id) ON DELETE CASCADE,
    plan_key             text NOT NULL REFERENCES plans (key),
    status               text NOT NULL DEFAULT 'activa' CHECK (status IN ('activa', 'prueba', 'cancelada', 'impagada')),
    current_period_start timestamptz NOT NULL DEFAULT now(),
    current_period_end   timestamptz,
    cancel_at_period_end boolean NOT NULL DEFAULT false,
    trial_used           boolean NOT NULL DEFAULT false,
    provider             text NOT NULL DEFAULT 'sim',
    customer_ref         text NOT NULL DEFAULT '',
    payment_method       text NOT NULL DEFAULT '',
    invoice_seq          integer NOT NULL DEFAULT 0,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX org_subscriptions_renewal_idx ON org_subscriptions (current_period_end) WHERE current_period_end IS NOT NULL;

-- Límites puestos a mano por el administrador de la instalación: una fila por recurso. limit_value NULL = ilimitado.
CREATE TABLE org_quota_overrides (
    org_id      uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    resource    text NOT NULL CHECK (resource IN ('members', 'projects', 'agents', 'tokens_per_user', 'storage_mb', 'audit_days')),
    limit_value integer CHECK (limit_value >= 0),
    note        text NOT NULL DEFAULT '',
    set_by      uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at  timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (org_id, resource)
);

CREATE TABLE invoices (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id       uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    number       text NOT NULL,
    period_start timestamptz NOT NULL,
    period_end   timestamptz NOT NULL,
    amount_cents integer NOT NULL CHECK (amount_cents >= 0),
    currency     text NOT NULL DEFAULT 'USD',
    status       text NOT NULL CHECK (status IN ('pagada', 'fallida')),
    provider     text NOT NULL,
    external_ref text NOT NULL DEFAULT '',
    lines        jsonb NOT NULL DEFAULT '[]',
    created_at   timestamptz NOT NULL DEFAULT now(),
    paid_at      timestamptz
);
CREATE UNIQUE INDEX invoices_org_number_key ON invoices (org_id, number);
CREATE INDEX invoices_org_created_idx ON invoices (org_id, created_at DESC);

-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['org_subscriptions', 'org_quota_overrides', 'invoices']
    LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('CREATE POLICY aislada_por_org ON %I USING (jighub_rls_ok(org_id)) WITH CHECK (jighub_rls_ok(org_id))', t);
    END LOOP;
END $$;
-- +goose StatementEnd

-- Las organizaciones que ya existen son de una instalación propia: nada se limita.
INSERT INTO org_subscriptions (org_id, plan_key, status) SELECT id, 'autoalojado', 'activa' FROM organizations;

-- +goose Down
DROP TABLE invoices;
DROP TABLE org_quota_overrides;
DROP TABLE org_subscriptions;
DROP TABLE plans;
