package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// La página de un hito (docs/diseno/HITOS.md): la ve quien ve el proyecto; ordena quien gestiona issues (project.land).

// MilestoneDetailVM es el dato de la página de un hito.
type MilestoneDetailVM struct {
	Page
	Perms       issuePerms
	D           issues.MilestoneDetail
	Base        string // la del proyecto
	Description string // la del hito, ya pintada y saneada
	Now         time.Time
	Map         issues.DepMap // dependencias abiertas del hito
	// Targets son los otros hitos abiertos, para pasarles las abiertas al cerrar; solo para quien puede cerrarlo.
	Targets []issues.Milestone
	// Proposals son las propuestas puestas en el hito (hito_propuesta.templ).
	Proposals issues.MilestoneProposals
}

func milestoneHref(base string, id uuid.UUID) string { return base + "/hitos/" + id.String() }

func (s *Server) milestoneDetailPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	state := "open"
	if r.URL.Query().Get("ver") == "cerradas" {
		state = "closed"
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("pagina"))
	p := convProject(ref)
	d, err := s.issues.MilestoneDetail(ctx, p, id, state, page)
	if errors.Is(err, issues.ErrMilestone) {
		s.notFound(w, r)
		return
	} else if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer el hito", err.Error())
		return
	}
	pg, err := s.issuePage0(ctx, ref, u, d.Milestone.Title, Crumb{Label: "Hitos", Href: ref.Base() + "/hitos"}, Crumb{Label: d.Milestone.Title})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.Active = "hitos"
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	vm := MilestoneDetailVM{Page: pg, Perms: s.issuePerms(ctx, u, ref), D: d, Base: ref.Base(), Now: time.Now()}
	if vm.Map, err = s.issues.DepMap(ctx, p, &id); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las dependencias del hito", err.Error())
		return
	}
	if vm.Proposals, err = s.issues.MilestoneProposals(ctx, p, id); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las propuestas del hito", err.Error())
		return
	}
	if vm.Perms.Triage && d.Milestone.State == "open" && d.Milestone.Open+vm.Proposals.Open > 0 {
		all, err := s.issues.Milestones(ctx, p)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los hitos", err.Error())
			return
		}
		for _, m := range all {
			if m.State == "open" && m.ID != id {
				vm.Targets = append(vm.Targets, m)
			}
		}
	}
	if d.Milestone.Description != "" {
		vm.Description = s.conv.RenderMarkdown(ctx, p, d.Milestone.Description)
	}
	s.render(w, r, http.StatusOK, milestoneDetailView(vm))
}

func (s *Server) milestoneOrder(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	n, _ := strconv.Atoi(r.FormValue("n"))
	back := milestoneHref(ref.Base(), id)
	pos, err := s.issues.MoveInMilestone(r.Context(), convProject(ref), id, n, r.FormValue("mover"))
	switch {
	case errors.Is(err, issues.ErrMilestone):
		s.notFound(w, r)
		return
	case errors.Is(err, issues.ErrMilestoneOrderMax):
		s.setFlash(w, "hito-orden-tope")
	case errors.Is(err, issues.ErrNotFound), errors.Is(err, issues.ErrMilestoneMove):
		s.setFlash(w, "hito-orden")
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos guardar el orden", err.Error())
		return
	default: // a la página donde quedó, con la fila a la vista
		back += "?pagina=" + strconv.Itoa(pos/issues.PerPage+1) + "#fila-" + strconv.Itoa(n)
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// milestoneDueText dice el vencimiento en palabras; vacío sin fecha.
func milestoneDueText(m issues.Milestone, now time.Time) string {
	if m.Due == nil {
		return ""
	}
	y, mo, d := now.Date()
	days := int((m.Due.Unix() - time.Date(y, mo, d, 0, 0, 0, 0, m.Due.Location()).Unix()) / 86400)
	when := "vence el "
	if days < 0 {
		when = "venció el "
	}
	out := when + ui.Fecha(*m.Due)
	if m.State != "open" {
		return out
	}
	switch {
	case days == 0:
		return out + " (hoy)"
	case days > 0:
		return out + " (" + plural(days, "día más", "días más") + ")"
	}
	return out + " (hace " + plural(-days, "día", "días") + ")"
}

// Medidas de la gráfica: el SVG se estira al ancho de la página.
const chartW, chartH = 600, 120

// milestoneLine son los puntos de una línea de la gráfica; closed elige las cerradas en vez del total.
func milestoneLine(pts []issues.MilestonePoint, closed bool) string {
	top := 1
	for _, p := range pts {
		top = max(top, p.Total)
	}
	var b strings.Builder
	for i, p := range pts {
		v := p.Total
		if closed {
			v = p.Closed
		}
		x := i * chartW / max(1, len(pts)-1)
		y := chartH - 2 - v*(chartH-4)/top
		b.WriteString(strconv.Itoa(x) + "," + strconv.Itoa(y) + " ")
	}
	return strings.TrimSpace(b.String())
}

func milestoneChartSummary(pts []issues.MilestonePoint) string {
	if len(pts) == 0 {
		return ""
	}
	last := pts[len(pts)-1]
	return "Del " + ui.Fecha(pts[0].Day) + " al " + ui.Fecha(last.Day) + ": " +
		strconv.Itoa(last.Closed) + " cerradas de " + strconv.Itoa(last.Total) + "."
}
