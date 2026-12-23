-- +goose Up
-- Medición de uso para facturar: una foto por organización y día (UTC). El uso de un mes son los máximos y la media de sus
-- fotos, más las ejecuciones de org_usage_months. La toma un trabajo de la cola (internal/informeuso); no cobra nada.
CREATE TABLE org_usage_days (
    org_id        uuid   NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    day           date   NOT NULL,
    members       integer NOT NULL CHECK (members >= 0),       -- personas que son miembros
    agents        integer NOT NULL CHECK (agents >= 0),        -- agentes que son miembros
    projects      integer NOT NULL CHECK (projects >= 0),
    storage_bytes bigint NOT NULL CHECK (storage_bytes >= 0),  -- el total de «jighub admin uso»
    plan_key      text   NOT NULL,                             -- el plan de ese día; vacío: sin suscripción
    PRIMARY KEY (org_id, day)
);

CREATE INDEX org_usage_days_day ON org_usage_days (day);

SELECT jighub_rls_aplicar('org_usage_days', NULL, NULL, 'estricta');

-- +goose Down
-- jighub:corte: volver atrás pierde la medición guardada.
DROP TABLE org_usage_days;
