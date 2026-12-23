package api

// El informe de uso de la instalación: GET /api/v1/instance/usage, lo mismo que «jighub admin uso» (internal/informeuso).
// Solo para la persona que la administra.

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/informeuso"
)

type instanceUsagePeopleJSON struct {
	Total     int `json:"total"`
	Active    int `json:"active"`
	Inactive  int `json:"inactive"`
	Disabled  int `json:"disabled"`
	NeverSeen int `json:"never_seen"`
}

type instanceUsageAgentsJSON struct {
	Total    int `json:"total"`
	Disabled int `json:"disabled"`
}

type instanceUsageOrgJSON struct {
	Slug     string `json:"slug"`
	Name     string `json:"name"`
	Members  int64  `json:"members"`
	Projects int64  `json:"projects"`
	Archived int64  `json:"archived_projects"`
	Code     int64  `json:"code_bytes"`
	Releases int64  `json:"release_bytes"`
	Packages int64  `json:"package_bytes"`
	Other    int64  `json:"other_bytes"`
	Total    int64  `json:"total_bytes"`
}

type instanceUsageAccountJSON struct {
	Handle     string     `json:"handle"`
	State      string     `json:"state"` // active, inactive o disabled
	Admin      bool       `json:"admin"`
	CreatedAt  time.Time  `json:"created_at"`
	LastActive *time.Time `json:"last_active,omitempty"`
}

type instanceUsageJSON struct {
	Generated     time.Time                  `json:"generated_at"`
	InactiveDays  int                        `json:"inactive_days"`
	People        instanceUsagePeopleJSON    `json:"people"`
	Agents        instanceUsageAgentsJSON    `json:"agents"`
	Organizations []instanceUsageOrgJSON     `json:"organizations"`
	Accounts      []instanceUsageAccountJSON `json:"accounts"`
}

func usageReportJSON(r informeuso.Informe) instanceUsageJSON {
	out := instanceUsageJSON{Generated: r.Generated, InactiveDays: r.InactiveDays, People: instanceUsagePeopleJSON(r.People),
		Agents: instanceUsageAgentsJSON(r.Agents), Organizations: []instanceUsageOrgJSON{}, Accounts: []instanceUsageAccountJSON{}}
	for _, o := range r.Organizations {
		out.Organizations = append(out.Organizations, instanceUsageOrgJSON(o))
	}
	for _, c := range r.Accounts {
		out.Accounts = append(out.Accounts, instanceUsageAccountJSON(c))
	}
	return out
}

func (a *API) registerInstanceUsage() {
	a.handle("GET /api/v1/instance/usage", a.need(a.instanceUsage))
}

// SetInstanceUsage conecta quien arma el informe; sin él la ruta contesta 503.
func (a *API) SetInstanceUsage(f func(context.Context, int) (informeuso.Informe, error)) {
	a.usageReport = f
}

func (a *API) instanceUsage(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "usage")
		return
	}
	if a.usageReport == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no prepara su informe de uso.")
		return
	}
	asCSV, good := csvWanted(w, r)
	if !good {
		return
	}
	q := r.URL.Query()
	days := informeuso.DefaultDays
	if v := q.Get("inactive_days"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > 36500 {
			fail(w, http.StatusBadRequest, "invalid_request", "`inactive_days` es un número de días mayor que cero.")
			return
		}
		days = n
	}
	section := q.Get("section")
	if asCSV && section != informeuso.SeccionOrgs && section != informeuso.SeccionCuentas {
		failChoice(w, http.StatusBadRequest, "invalid_request", "section", []string{informeuso.SeccionOrgs, informeuso.SeccionCuentas})
		return
	}
	report, err := a.usageReport(r.Context(), days)
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo preparar el informe de uso.")
		return
	}
	a.au.Log(r.Context(), audit.Event{Action: audit.UsageReportRead, ResourceKind: "instance", ResourceID: "uso", IP: c.ip,
		Detail: map[string]any{"origen": "api"}}.By(c.actor))
	w.Header().Set("Cache-Control", "no-store")
	if asCSV {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="uso-`+section+`.csv"`)
		_ = report.WriteCSV(w, section)
		return
	}
	ok(w, usageReportJSON(report))
}
