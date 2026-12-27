package api

// Las cuotas de una organización, para quien opera la instalación (modo cloud): su plan, lo que usa, sus límites y las
// excepciones sobre lo del plan. Lo mismo que «jighub admin cuotas» y que «Límites a mano» en la web. Lo que se enseña a
// la propia organización sale en GET /api/v1/orgs/{org}.

import (
	"context"
	"errors"
	"net/http"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/quota"
	"jighub/internal/store"
)

const (
	instanceQuotasPath = "/api/v1/instance/organizations/{org}/quotas"
	instanceQuotaPath  = instanceQuotasPath + "/{resource}"
	instancePlanPath   = "/api/v1/instance/organizations/{org}/plan"
)

type instanceQuotaOverrideJSON struct {
	// Value es null si la excepción es «sin límite».
	Value     *int      `json:"value"`
	Note      string    `json:"note,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type instanceQuotaLineJSON struct {
	Resource string `json:"resource"`
	Label    string `json:"label"`
	Used     int    `json:"used"`
	// Limit es el que rige (null: sin límite); PlanLimit, el que daría el plan sin la excepción.
	Limit     *int                       `json:"limit"`
	PlanLimit *int                       `json:"plan_limit"`
	OverQuota bool                       `json:"over_quota"`
	Override  *instanceQuotaOverrideJSON `json:"override,omitempty"`
}

type instanceQuotaJSON struct {
	Org      string `json:"org"`
	Plan     string `json:"plan"`
	PlanName string `json:"plan_name"`
	// Enforced es false en una instalación de una sola empresa: nada se limita y no se puede fijar nada.
	Enforced  bool                    `json:"enforced"`
	Plans     []string                `json:"plans"`
	Resources []instanceQuotaLineJSON `json:"resources"`
}

type instanceQuotaIn struct {
	Limit     *int   `json:"limit,omitempty"`
	Unlimited bool   `json:"unlimited,omitempty"`
	Note      string `json:"note,omitempty"`
}

type instanceOrgPlanIn struct {
	Plan string `json:"plan"`
}

func (a *API) registerInstanceQuotas() {
	a.handle("GET "+instanceQuotasPath, a.need(a.instanceQuotasGet))
	a.handle("PUT "+instanceQuotaPath, a.need(a.instanceQuotaPut))
	a.handle("DELETE "+instanceQuotaPath, a.need(a.instanceQuotaDelete))
	a.handle("PUT "+instancePlanPath, a.need(a.instanceOrgPlanPut))
}

// instanceOrgQuota pasa a quien opera la instalación y lee la organización de la ruta; con false ya respondió.
func (a *API) instanceOrgQuota(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, bool) {
	var org store.Organization
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "quotas")
		return org, false
	}
	if a.d.Quota == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no maneja cuotas por la API.")
		return org, false
	}
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if sinLeer(w, r, err) {
		return org, false
	}
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "Esa organización no existe.")
		return org, false
	}
	w.Header().Set("Cache-Control", "no-store")
	return org, true
}

func (a *API) instanceQuotaView(w http.ResponseWriter, ctx context.Context, org store.Organization) {
	v, err := a.d.Quota.View(ctx, org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudieron leer las cuotas.")
		return
	}
	out := instanceQuotaJSON{Org: org.Slug, Plan: v.Summary.Plan.Key, PlanName: v.Summary.Plan.Name, Enforced: v.Summary.Enforced,
		Plans: []string{}, Resources: []instanceQuotaLineJSON{}}
	for _, p := range v.Plans {
		out.Plans = append(out.Plans, p.Key)
	}
	for _, ln := range v.Summary.Lines {
		line := instanceQuotaLineJSON{Resource: string(ln.Resource), Label: ln.Resource.Label(), Used: ln.Used, Limit: ln.Limit,
			PlanLimit: a.d.Quota.LimitOf(v.Summary.Plan, ln.Resource), OverQuota: ln.Over}
		for _, e := range v.Exceptions {
			if e.Resource == ln.Resource {
				line.Override = &instanceQuotaOverrideJSON{Value: e.Value, Note: e.Note, UpdatedAt: e.UpdatedAt.UTC()}
			}
		}
		out.Resources = append(out.Resources, line)
	}
	ok(w, out)
}

// failQuotaChange traduce lo que devuelven los cambios del operador.
func failQuotaChange(w http.ResponseWriter, err error) {
	var bad quota.BadValue
	switch {
	case errors.As(err, &bad):
		fail(w, http.StatusUnprocessableEntity, "invalid", bad.Msg)
	case errors.Is(err, quota.ErrSingleCompany):
		failConflict(w, "conflict", err)
	case errors.Is(err, quota.ErrNotSet), errors.Is(err, quota.ErrNoPlan):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	default:
		fail(w, http.StatusInternalServerError, "internal", "No se pudo cambiar la cuota.")
	}
}

func (a *API) instanceQuotasGet(w http.ResponseWriter, r *http.Request, c caller) {
	if org, ready := a.instanceOrgQuota(w, r, c); ready {
		a.instanceQuotaView(w, r.Context(), org)
	}
}

func (a *API) instanceQuotaPut(w http.ResponseWriter, r *http.Request, c caller) {
	org, ready := a.instanceOrgQuota(w, r, c)
	if !ready {
		return
	}
	var in instanceQuotaIn
	if !readStrict(w, r, &in) {
		return
	}
	if (in.Limit == nil) == !in.Unlimited {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Di `limit` (un número de 0 en adelante) o `unlimited: true`, uno de los dos.")
		return
	}
	by := c.actor.ID
	err := a.d.Quota.Change(r.Context(), org.ID, func(q *store.Queries) error {
		return quota.SetLimit(r.Context(), q, org, quota.Resource(r.PathValue("resource")), in.Limit, in.Note, &by, audit.Event{IP: c.ip}.By(c.actor))
	})
	if err != nil {
		failQuotaChange(w, err)
		return
	}
	a.instanceQuotaView(w, r.Context(), org)
}

func (a *API) instanceQuotaDelete(w http.ResponseWriter, r *http.Request, c caller) {
	org, ready := a.instanceOrgQuota(w, r, c)
	if !ready {
		return
	}
	err := a.d.Quota.Change(r.Context(), org.ID, func(q *store.Queries) error {
		return quota.ClearLimit(r.Context(), q, org, quota.Resource(r.PathValue("resource")), audit.Event{IP: c.ip}.By(c.actor))
	})
	if err != nil {
		failQuotaChange(w, err)
		return
	}
	a.instanceQuotaView(w, r.Context(), org)
}

func (a *API) instanceOrgPlanPut(w http.ResponseWriter, r *http.Request, c caller) {
	org, ready := a.instanceOrgQuota(w, r, c)
	if !ready {
		return
	}
	var in instanceOrgPlanIn
	if !readStrict(w, r, &in) {
		return
	}
	err := a.d.Quota.Change(r.Context(), org.ID, func(q *store.Queries) error {
		_, err := a.d.Quota.SetPlan(r.Context(), q, org, in.Plan, time.Now(), audit.Event{IP: c.ip}.By(c.actor))
		return err
	})
	if err != nil {
		failQuotaChange(w, err)
		return
	}
	a.instanceQuotaView(w, r.Context(), org)
}
