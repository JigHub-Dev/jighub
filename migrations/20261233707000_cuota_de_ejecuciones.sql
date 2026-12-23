-- +goose Up
-- Cuota de ejecuciones de tareas por organización y mes natural (UTC): un límite más del plan, con excepciones por
-- organización como los demás (internal/quota). NULL: ilimitado.

-- jighub:compatible: columna nueva que admite NULL; el binario anterior no la lee ni la escribe.
ALTER TABLE plans ADD COLUMN limit_runs_month integer CHECK (limit_runs_month >= 0);
-- Números de ejemplo, como los demás límites sembrados.
UPDATE plans SET limit_runs_month = CASE key WHEN 'gratis' THEN 300 WHEN 'equipo' THEN 5000 WHEN 'empresa' THEN 50000 END
    WHERE key IN ('gratis', 'equipo', 'empresa');

-- jighub:compatible: la restricción nueva admite todo lo que admitía la anterior y un valor más.
ALTER TABLE org_quota_overrides DROP CONSTRAINT org_quota_overrides_resource_check;
-- jighub:compatible: se vuelve a poner con un valor más; las filas que hay ya la cumplen.
ALTER TABLE org_quota_overrides ADD CONSTRAINT org_quota_overrides_resource_check
    CHECK (resource IN ('members', 'projects', 'agents', 'tokens_per_user', 'storage_mb', 'audit_days', 'runs_month'));

-- Lo que se cuenta por organización y mes. Aparte de las ejecuciones, para que borrarlas (a mano o por retención) no
-- devuelva cupo ni cambie lo que se factura.
CREATE TABLE org_usage_months (
    org_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    month  date NOT NULL CHECK (EXTRACT(day FROM month) = 1),
    runs   integer NOT NULL DEFAULT 0 CHECK (runs >= 0),
    PRIMARY KEY (org_id, month)
);

SELECT jighub_rls_aplicar('org_usage_months', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE org_usage_months;
-- jighub:corte: volver atrás borra las excepciones de ejecuciones.
DELETE FROM org_quota_overrides WHERE resource = 'runs_month';
ALTER TABLE org_quota_overrides DROP CONSTRAINT org_quota_overrides_resource_check;
ALTER TABLE org_quota_overrides ADD CONSTRAINT org_quota_overrides_resource_check
    CHECK (resource IN ('members', 'projects', 'agents', 'tokens_per_user', 'storage_mb', 'audit_days'));
ALTER TABLE plans DROP COLUMN limit_runs_month;
