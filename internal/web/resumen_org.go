package web

// /orgs/{org}/resumen: lo de un periodo entre los proyectos de la organización que quien mira puede leer
// (community.OrgPeriodSummary). Es la misma vista para todos: cada uno ve sumado solo lo suyo.

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/community"
	"jighub/internal/store"
)

// OrgPeriodVM es la pantalla.
type OrgPeriodVM struct {
	Page         Page
	Org          store.Organization
	Days         int // 7, 30 o 90; 0 con fechas
	Since, Until string
	Problem      string
	Data         community.OrgPeriod
}

// query es el periodo que se mira, para abrir el resumen de un proyecto con el mismo.
func (vm OrgPeriodVM) query() string {
	switch {
	case vm.Days > 0:
		return "?dias=" + strconv.Itoa(vm.Days)
	case vm.Since != "":
		q := "?desde=" + vm.Data.From.Format(time.DateOnly)
		if vm.Until != "" {
			q += "&hasta=" + vm.Data.To.Add(-time.Second).Format(time.DateOnly)
		}
		return q
	}
	return ""
}

func (s *Server) orgPeriodPage(w http.ResponseWriter, r *http.Request) {
	ctx, q := r.Context(), r.URL.Query()
	var up *store.User
	viewer, logged := s.currentUser(r)
	if logged {
		up = &viewer
	}
	org, err := s.q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil || !s.orgShown(ctx, org, up) {
		s.notFound(w, r)
		return
	}
	vm := OrgPeriodVM{Org: org, Since: q.Get("desde"), Until: q.Get("hasta")}
	from, to, err := community.PeriodWindow(q.Get("dias"), vm.Since, vm.Until, time.Now())
	switch {
	case errors.Is(err, community.ErrPeriod):
		vm.Problem = "Elige entre 1 y 366 días, o dos fechas con como mucho 366 días entre ellas."
	case vm.Since == "" && vm.Until == "":
		vm.Days = 7
		if n, err := strconv.Atoi(q.Get("dias")); err == nil {
			vm.Days = n
		}
	}
	vm.Page = s.liteUser(w, r, up, "", "Resumen de "+org.Name, Crumb{Label: org.Name, Href: "/" + org.Slug}, Crumb{Label: "Resumen del periodo"})
	if vm.Problem != "" {
		s.render(w, r, http.StatusBadRequest, orgPeriodView(vm))
		return
	}
	all, _ := s.visibleProjects(ctx, up)
	var mine []store.Project
	for _, p := range all {
		if p.OrgID == org.ID {
			mine = append(mine, p)
		}
	}
	if vm.Data, err = s.com.OrgPeriodSummary(ctx, org.Slug, mine, from, to); err != nil {
		slog.ErrorContext(ctx, "resumen de la organización", "organizacion", org.ID, "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, "No pudimos armar el resumen", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
		return
	}
	if serveResponseDownload(w, r, q.Get("formato"), org.Slug, vm.Data.Responses) {
		return
	}
	s.render(w, r, http.StatusOK, orgPeriodView(vm))
}

func orgPeriodSpan(p community.OrgPeriod) string {
	return "Del " + p.From.Format(time.DateOnly) + " al " + p.To.Add(-time.Second).Format(time.DateOnly) + " (UTC), en los proyectos que puedes ver."
}

// orgPeriodTotals dice los totales en una frase.
func orgPeriodTotals(c community.OrgPeriodCounts) string {
	return "Entraron " + strconv.Itoa(c.Landed) + " cambios: " + strconv.Itoa(c.Verified) + " en verde, " + strconv.Itoa(c.Pending) +
		" sin probar todavía y " + strconv.Itoa(c.Reverted) + " revertidos."
}

// orgPeriodLine son las cifras de un proyecto; lo que está a cero no se dice.
func orgPeriodLine(c community.OrgPeriodCounts) string {
	out := ""
	add := func(n int, one, many string) {
		if n == 0 {
			return
		}
		if out != "" {
			out += " · "
		}
		if n == 1 {
			out += "1 " + one
			return
		}
		out += strconv.Itoa(n) + " " + many
	}
	add(c.Verified, "cambio en verde", "cambios en verde")
	add(c.Pending, "sin probar", "sin probar")
	add(c.Reverted, "revertido", "revertidos")
	add(c.IssuesOpened, "issue abierto", "issues abiertos")
	add(c.IssuesClosed, "issue cerrado", "issues cerrados")
	add(c.DiscussionsOpened, "discusión abierta", "discusiones abiertas")
	add(c.DiscussionsClosed, "discusión cerrada", "discusiones cerradas")
	add(c.Releases, "versión", "versiones")
	return out
}
