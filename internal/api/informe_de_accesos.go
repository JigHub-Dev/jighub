package api

// «Quién puede qué»: el informe de accesos (internal/accounts/quien_puede.go), en JSON o en CSV.

import (
	"net/http"
	"strconv"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/store"
)

func (a *API) registerAccessReports() {
	a.handle("GET /api/v1/orgs/{org}/access-report", a.need(a.orgAccessReport))
	a.handle("GET /api/v1/projects/{org}/{project}/access-report", a.need(a.projectAccessReport))
	a.handle("GET /api/v1/user/access-report", a.need(a.ownAccessReport))
}

// csvWanted lee format; ok falso: ya se contestó el error.
func csvWanted(w http.ResponseWriter, r *http.Request) (bool, bool) {
	switch r.URL.Query().Get("format") {
	case "", "json":
		return false, true
	case "csv":
		return true, true
	}
	failDetails(w, http.StatusBadRequest, "bad_request", "format solo admite json o csv.",
		campoerr.Dato{Field: "format", Allowed: []string{"json", "csv"}})
	return false, false
}

// accessReply contesta el informe. Lo que se baja de una organización o un proyecto queda en la auditoría.
func (a *API) accessReply(w http.ResponseWriter, r *http.Request, c caller, rep accounts.AccessReport, org *store.Organization, kind, id string, asCSV bool) {
	if org != nil {
		format := "json"
		if asCSV {
			format = "csv"
		}
		if err := a.d.Accounts.LogAccessExport(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org.ID, kind, id, format, len(rep.Rows)); err != nil {
			a.failAccounts(w, err)
			return
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	if !asCSV {
		ok(w, rep)
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="quien-puede-que.csv"`)
	w.Header().Set("X-Truncated", strconv.FormatBool(rep.Truncated))
	_ = rep.WriteCSV(w)
}

func (a *API) orgAccessReport(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	asCSV, good := csvWanted(w, r)
	if !good {
		return
	}
	q := r.URL.Query()
	rep, err := a.d.Accounts.OrgAccessReport(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org,
		accounts.ReportFilter{Project: q.Get("project"), Account: q.Get("account")})
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	a.accessReply(w, r, c, rep, &org, "org", org.Slug, asCSV)
}

func (a *API) projectAccessReport(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	asCSV, good := csvWanted(w, r)
	if !good {
		return
	}
	rep, err := a.d.Accounts.ProjectAccessReport(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, p)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	a.accessReply(w, r, c, rep, &org, "project", p.Slug, asCSV)
}

// ownAccessReport es lo propio, o lo de un agente del que responde quien llama.
func (a *API) ownAccessReport(w http.ResponseWriter, r *http.Request, c caller) {
	u, good := a.self(w, r, c, authz.UserRead)
	if !good || !a.accountsReady(w) {
		return
	}
	asCSV, good := csvWanted(w, r)
	if !good {
		return
	}
	if handle := r.URL.Query().Get("agent"); handle != "" {
		agent, err := a.d.Q.GetUserByHandle(r.Context(), handle)
		if sinLeer(w, r, err) {
			return
		}
		if err != nil || agent.Kind != "agent" || agent.DeletedAt.Valid {
			fail(w, http.StatusNotFound, "not_found", "Esa cuenta no existe o no respondes por ella.")
			return
		}
		u = agent
	}
	rep, err := a.d.Accounts.MyAccess(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, u)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	a.accessReply(w, r, c, rep, nil, "", "", asCSV)
}
