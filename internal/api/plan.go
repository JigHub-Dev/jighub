package api

import (
	"context"
	"log/slog"
	"time"

	"jighub/internal/quota"
	"jighub/internal/store"
)

// planJSON es el plan de una organización. En una instalación de una sola empresa (enforced: false) es `autoalojado` y nada se limita.
type planJSON struct {
	Key               string     `json:"key"`
	Name              string     `json:"name"`
	Status            string     `json:"status"`
	MonthlyCents      int        `json:"monthly_cents"`
	Currency          string     `json:"currency"`
	CurrentPeriodEnd  *time.Time `json:"current_period_end,omitempty"`
	CancelAtPeriodEnd bool       `json:"cancel_at_period_end"`
	Enforced          bool       `json:"enforced"`
}

// usageJSON es lo que se usa de un recurso frente a su límite. limit null: ilimitado. storage_mb va en MB; audit_days es la
// historia guardada y su límite, cuánta se puede consultar.
type usageJSON struct {
	Used      *int `json:"used"`
	Limit     *int `json:"limit"`
	OverQuota bool `json:"over_quota"`
}

// SetQuota da a la API el servicio de cuotas (plan y uso en GET /orgs/{org}).
func (a *API) SetQuota(q *quota.Service) { a.d.Quota = q }

// planAndUsage lee el plan y el uso de la organización. Quien llama ya comprobó org.read. Si algo falla devuelve nil: la
// organización se muestra sin esos campos.
func (a *API) planAndUsage(ctx context.Context, org store.Organization) (*planJSON, map[string]usageJSON) {
	if a.d.Quota == nil {
		return nil, nil
	}
	sum, err := a.d.Quota.SummarizeOrg(ctx, org.ID)
	if err != nil {
		slog.Error("api: no se pudo leer el plan de la organización", "org", org.Slug, "error", err)
		return nil, nil
	}
	p := &planJSON{Key: sum.Plan.Key, Name: sum.Plan.Name, Status: sum.Sub.Status, MonthlyCents: int(sum.Plan.MonthlyCents), Currency: sum.Plan.Currency,
		CancelAtPeriodEnd: sum.Sub.CancelAtPeriodEnd, Enforced: sum.Enforced}
	if sum.Sub.CurrentPeriodEnd.Valid {
		t := sum.Sub.CurrentPeriodEnd.Time
		p.CurrentPeriodEnd = &t
	}
	usage := map[string]usageJSON{}
	for _, ln := range sum.Lines {
		u := usageJSON{Limit: ln.Limit, OverQuota: ln.Over}
		n := ln.Used
		u.Used = &n
		usage[string(ln.Resource)] = u
	}
	return p, usage
}
