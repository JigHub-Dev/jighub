package audit

// Acciones de planes, cuotas y facturación (modo de prueba).
const (
	BillingPlanChanged   = "billing.plan.changed"
	BillingCancelled     = "billing.cancelled"
	BillingResumed       = "billing.resumed"
	BillingMethodSet     = "billing.payment_method.set"
	BillingInvoiceIssued = "billing.invoice.issued"
	BillingRenewed       = "billing.renewed"
	QuotaOverrideSet     = "quota.override.set"
	QuotaOverrideCleared = "quota.override.cleared"
	// QuotaExceeded registra una operación rechazada porque la organización agotó un límite de su plan.
	QuotaExceeded = "quota.exceeded"
)
