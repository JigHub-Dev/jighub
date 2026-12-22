-- ---- planes, cuotas y facturación simulada ----

-- name: ListPlans :many
SELECT * FROM plans ORDER BY position, key;

-- name: GetPlan :one
SELECT * FROM plans WHERE key = $1;

-- name: GetOrgSubscription :one
SELECT * FROM org_subscriptions WHERE org_id = $1;

-- Bloquea la fila de la suscripción hasta el final de la transacción: serializa los cambios de plan y la numeración de facturas.
-- name: LockOrgSubscription :one
SELECT * FROM org_subscriptions WHERE org_id = $1 FOR UPDATE;

-- Bloquea la organización sin chocar con las inserciones que la referencian: serializa las comprobaciones de cuota.
-- name: LockOrgForQuota :one
SELECT id FROM organizations WHERE id = $1 FOR NO KEY UPDATE;

-- name: InsertOrgSubscription :one
INSERT INTO org_subscriptions (org_id, plan_key, status, provider)
VALUES ($1, $2, 'activa', $3)
ON CONFLICT (org_id) DO NOTHING
RETURNING *;

-- name: SetOrgSubscription :one
UPDATE org_subscriptions SET plan_key = $2, status = $3, current_period_start = $4, current_period_end = $5,
    cancel_at_period_end = $6, trial_used = $7, updated_at = now()
WHERE org_id = $1 RETURNING *;

-- Plan puesto sin cobro (por la administración, o al retirar uno obtenido sin pagar): activo, sin periodo ni renovación.
-- name: AssignOrgPlan :exec
UPDATE org_subscriptions SET plan_key = $2, status = 'activa', current_period_start = $3, current_period_end = NULL,
    cancel_at_period_end = false, provider = $4, payment_method = '', updated_at = now()
WHERE org_id = $1;

-- Organizaciones con un plan de pago conseguido con el proveedor de pruebas, o sea sin pagar.
-- name: ListUnpaidPlanOrgs :many
SELECT s.org_id FROM org_subscriptions s JOIN plans p ON p.key = s.plan_key
WHERE s.provider = 'sim' AND p.monthly_cents > 0 ORDER BY s.org_id;

-- name: SetSubscriptionCancel :one
UPDATE org_subscriptions SET cancel_at_period_end = $2, updated_at = now() WHERE org_id = $1 RETURNING *;

-- name: SetSubscriptionStatus :exec
UPDATE org_subscriptions SET status = $2, updated_at = now() WHERE org_id = $1;

-- name: SetSubscriptionCustomer :exec
UPDATE org_subscriptions SET customer_ref = $2, updated_at = now() WHERE org_id = $1;

-- name: SetSubscriptionPaymentMethod :exec
UPDATE org_subscriptions SET payment_method = $2, updated_at = now() WHERE org_id = $1;

-- name: NextInvoiceSeq :one
UPDATE org_subscriptions SET invoice_seq = invoice_seq + 1 WHERE org_id = $1 RETURNING invoice_seq;

-- name: ListDueSubscriptions :many
SELECT org_id FROM org_subscriptions WHERE current_period_end IS NOT NULL AND current_period_end <= $1 ORDER BY current_period_end LIMIT $2;

-- name: InsertInvoice :one
INSERT INTO invoices (org_id, number, period_start, period_end, amount_cents, currency, status, provider, external_ref, lines, paid_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING *;

-- name: ListInvoices :many
SELECT * FROM invoices WHERE org_id = $1 ORDER BY created_at DESC, number DESC LIMIT $2;

-- name: GetInvoiceByNumber :one
SELECT * FROM invoices WHERE org_id = $1 AND number = $2;

-- name: ListQuotaOverrides :many
SELECT * FROM org_quota_overrides WHERE org_id = $1 ORDER BY resource;

-- name: UpsertQuotaOverride :exec
INSERT INTO org_quota_overrides (org_id, resource, limit_value, note, set_by)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (org_id, resource) DO UPDATE SET limit_value = EXCLUDED.limit_value, note = EXCLUDED.note, set_by = EXCLUDED.set_by, updated_at = now();

-- name: DeleteQuotaOverride :execrows
DELETE FROM org_quota_overrides WHERE org_id = $1 AND resource = $2;

-- Uso de una organización: personas y agentes miembros, invitaciones pendientes (las de un proyecto no guardan plaza) y proyectos.
-- name: OrgUsage :one
SELECT
    (SELECT count(*) FROM org_members m JOIN users u ON u.id = m.user_id WHERE m.org_id = $1 AND u.kind = 'person')::int AS members,
    (SELECT count(*) FROM org_members m JOIN users u ON u.id = m.user_id WHERE m.org_id = $1 AND u.kind = 'agent')::int AS agents,
    (SELECT count(*) FROM org_invitations WHERE org_id = $1 AND project_id IS NULL AND used_at IS NULL AND revoked_at IS NULL AND expires_at > now())::int AS pending_invitations,
    -- Cuentan también los que se están creando, derivando o importando: su plaza ya está tomada. Y lo que una importación que no
    -- terminó dejó escrito en jig, hasta que se borra o se registra.
    ((SELECT count(*) FROM projects WHERE org_id = $1)
        + (SELECT count(*) FROM project_reservations r WHERE r.org_id = $1 AND r.expires_at > now())
        + (SELECT count(*) FROM project_imports i WHERE i.org_id = $1 AND i.state IN ('awaiting_key', 'queued', 'cloning', 'importing', 'registering'))
        + (SELECT count(*) FROM project_import_writes w WHERE w.org_id = $1
            AND NOT EXISTS (SELECT 1 FROM project_imports i WHERE i.id = w.import_id AND i.state IN ('awaiting_key', 'queued', 'cloning', 'importing', 'registering', 'done'))
            -- Crear desde una plantilla apunta lo escrito con su reserva todavía viva: esa plaza ya está contada arriba.
            AND NOT EXISTS (SELECT 1 FROM project_reservations r WHERE r.org_id = w.org_id AND r.jigd_project = w.jigd_project AND r.expires_at > now())))::int AS projects;

-- Tokens vigentes de una cuenta (persona o agente): sin revocar y sin vencer.
-- name: CountActiveTokensOfUser :one
SELECT count(*)::int FROM api_tokens WHERE user_id = $1 AND revoked_at IS NULL AND expires_at > now();

-- Organizaciones que cuentan para los límites de una cuenta: aquellas de las que es miembro y, si es un agente, las de su responsable.
-- name: QuotaOrgsOfUser :many
SELECT DISTINCT org_id::uuid AS org_id FROM (
    SELECT m.org_id FROM org_members m WHERE m.user_id = $1
    UNION ALL
    SELECT m.org_id FROM org_members m JOIN users a ON a.responsible_user_id = m.user_id WHERE a.id = $1
    UNION ALL
    SELECT a.responsible_org_id FROM users a WHERE a.id = $1 AND a.responsible_org_id IS NOT NULL
) o;

-- Mayor número de tokens vigentes que tiene una misma cuenta de la organización.
-- name: MaxActiveTokensInOrg :one
SELECT coalesce(max(n), 0)::int FROM (
    SELECT count(t.id) AS n FROM org_members m
    LEFT JOIN api_tokens t ON t.user_id = m.user_id AND t.revoked_at IS NULL AND t.expires_at > now()
    WHERE m.org_id = $1 GROUP BY m.user_id
) x;

-- Salda las facturas rechazadas de una organización (se eligió un método de pago que sí sirve).
-- name: PayFailedInvoices :execrows
UPDATE invoices SET status = 'pagada', paid_at = $2 WHERE org_id = $1 AND status = 'fallida';
