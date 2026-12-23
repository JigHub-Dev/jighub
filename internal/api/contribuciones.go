package api

// GET /api/v1/orgs/{org}/contributions: cuánto hizo cada miembro y cada agente dentro de la organización en un periodo
// (internal/accounts/contribuciones.go).

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/community"
)

func init() {
	docs["GET /api/v1/orgs/{org}/contributions"] = opDoc{Tag: tOrgs, Summary: "Contribuciones de cada miembro y agente en un periodo", Perm: authz.OrgAudit, Resp: accounts.ContributionReport{},
		Query: []Param{{Name: "days", In: "query", Type: "integer", Desc: "Los últimos 1 a 366 días (por defecto 7). No cuenta si hay `since`."},
			{Name: "since", In: "query", Type: "string", Desc: "Fecha AAAA-MM-DD (UTC), incluida."},
			{Name: "until", In: "query", Type: "string", Desc: "Fecha AAAA-MM-DD (UTC), incluida; sin ella, hoy."},
			{Name: "project", In: "query", Type: "string", Desc: "Nombre corto de un proyecto de la organización."},
			{Name: "format", In: "query", Type: "string", Enum: []string{"json", "csv"}, Desc: "`json` (por omisión) o `csv`: una fila por cuenta y proyecto."}},
		Desc: "Cambios, propuestas, revisiones, issues, comentarios, ejecuciones y tokens de los miembros y agentes de la organización, solo en sus proyectos y solo de los que quien llama puede leer. No salen colaboradores externos ni nadie de fuera. Lo ve quien lee la auditoría; con un token, `org.audit.read` marcado y sin lista de proyectos."}
}

func (a *API) orgContributions(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good || !a.accountsReady(w) {
		return
	}
	q := r.URL.Query()
	asCSV, good := pulseAsCSV(w, q.Get("format"))
	if !good {
		return
	}
	from, to, err := community.PeriodWindow(q.Get("days"), q.Get("since"), q.Get("until"), time.Now())
	if errors.Is(err, community.ErrPeriod) {
		fail(w, http.StatusBadRequest, "invalid_request", "days va de 1 a 366; o since y until son fechas AAAA-MM-DD con como mucho 366 días entre ellas.")
		return
	}
	rep, err := a.d.Accounts.OrgContributions(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, q.Get("project"), from, to)
	if err != nil {
		var ae *accounts.Error
		if !errors.As(err, &ae) {
			slog.ErrorContext(r.Context(), "api: contribuciones de la organización", "organizacion", org.ID, "error", err)
		}
		a.failAccounts(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if asCSV {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="contribuciones-`+org.Slug+`.csv"`)
		if err := rep.WriteCSV(w); err != nil {
			slog.WarnContext(r.Context(), "api: contribuciones en CSV", "error", err)
		}
		return
	}
	ok(w, rep)
}
