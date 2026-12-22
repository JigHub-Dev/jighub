-- +goose Up
-- Webhooks por proyecto y por organización, con entregas firmadas e historial (docs/WEBHOOKS.md).
--
-- `project_id` nulo: el webhook recibe los eventos de todos los proyectos de la organización. El secreto de firma se
-- guarda cifrado con la clave maestra de la instalación (hace falta recuperarlo para firmar), nunca en claro.
-- `failures` cuenta las entregas seguidas que agotaron sus reintentos; al llegar al tope el webhook se pausa solo.

CREATE TABLE webhooks (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id        uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    project_id    uuid REFERENCES projects (id) ON DELETE CASCADE,
    name          text NOT NULL,
    url           text NOT NULL,
    format        text NOT NULL DEFAULT 'json' CHECK (format IN ('json', 'slack', 'discord')),
    events        text[] NOT NULL DEFAULT '{}',
    secret_sealed bytea NOT NULL,
    secret_hint   text NOT NULL DEFAULT '',
    active        boolean NOT NULL DEFAULT true,
    paused_at     timestamptz,
    paused_reason text NOT NULL DEFAULT '',
    failures      integer NOT NULL DEFAULT 0,
    created_by    uuid REFERENCES users (id) ON DELETE SET NULL,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT webhooks_name_len CHECK (char_length(name) BETWEEN 1 AND 80)
);
CREATE INDEX webhooks_org_idx ON webhooks (org_id, project_id);

CREATE TABLE webhook_deliveries (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    webhook_id       uuid NOT NULL REFERENCES webhooks (id) ON DELETE CASCADE,
    event_id         uuid NOT NULL,
    event_type       text NOT NULL,
    payload          jsonb NOT NULL,
    state            text NOT NULL DEFAULT 'pending' CHECK (state IN ('pending', 'delivered', 'failed')),
    attempts         integer NOT NULL DEFAULT 0,
    status_code      integer,
    error            text NOT NULL DEFAULT '',
    response_excerpt text NOT NULL DEFAULT '',
    duration_ms      integer,
    -- Un registro por intento (hasta 12): {n, at, status, ms, error}.
    attempt_log      jsonb NOT NULL DEFAULT '[]',
    redelivery_of    uuid REFERENCES webhook_deliveries (id) ON DELETE SET NULL,
    created_at       timestamptz NOT NULL DEFAULT now(),
    last_attempt_at  timestamptz,
    delivered_at     timestamptz
);
CREATE INDEX webhook_deliveries_hook_idx ON webhook_deliveries (webhook_id, created_at DESC, id DESC);
CREATE INDEX webhook_deliveries_created_idx ON webhook_deliveries (created_at);

-- +goose Down
DROP TABLE webhook_deliveries;
DROP TABLE webhooks;
