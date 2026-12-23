-- +goose Up
-- Presupuesto de tokens por proyecto y por agente (docs/diseno/PRESUPUESTO-DE-TOKENS.md). Lo pone una persona con permiso de
-- ajustes; el freno queda anotado aquí, así que borrar o rebajar gasto ya enviado no lo levanta.
-- jighub:compatible: una tabla nueva vacía.
CREATE TABLE token_budgets (
    id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    project_id     uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    account_id     uuid REFERENCES users (id) ON DELETE CASCADE, -- NULL: el de todo el proyecto
    period         text NOT NULL CHECK (period IN ('day', 'week', 'month')),
    tokens         bigint NOT NULL CHECK (tokens BETWEEN 1 AND 1000000000000000),
    warn_percent   integer NOT NULL DEFAULT 80 CHECK (warn_percent BETWEEN 1 AND 100),
    set_by         uuid REFERENCES users (id) ON DELETE SET NULL,
    since          timestamptz NOT NULL,              -- un envío atrasado no frena por un periodo que acabó antes
    floor_period   date,                              -- periodo en el que se levantó el freno…
    floor_tokens   bigint NOT NULL DEFAULT 0,         -- …y lo gastado entonces, que ya no cuenta
    stopped_at     timestamptz,                       -- el freno puesto
    stopped_period text NOT NULL DEFAULT '',
    stopped_used   bigint NOT NULL DEFAULT 0,
    stopped_limit  bigint NOT NULL DEFAULT 0,
    updated_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX token_budgets_scope ON token_budgets (project_id, account_id) NULLS NOT DISTINCT;
SELECT jighub_rls_aplicar('token_budgets', 'project_id', 'projects', 'estricta');

-- +goose Down
DROP TABLE token_budgets;
