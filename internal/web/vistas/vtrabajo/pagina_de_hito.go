package vtrabajo

import (
	"context"
	"github.com/google/uuid"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
	"time"
)

// MilestoneDetailVM es el dato de la página de un hito.
type MilestoneDetailVM struct {
	vbase.Page
	Perms       vbase.IssuePerms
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

func MilestoneHref(base string, id uuid.UUID) string { return base + "/hitos/" + id.String() }

// milestoneDueText dice el vencimiento en palabras; vacío sin fecha.
func milestoneDueText(ctx context.Context, m issues.Milestone, now time.Time) string {
	if m.Due == nil {
		return ""
	}
	y, mo, d := now.Date()
	days := int((m.Due.Unix() - time.Date(y, mo, d, 0, 0, 0, 0, m.Due.Location()).Unix()) / 86400)
	when := textos.IssuesTExpiresOn
	if days < 0 {
		when = textos.IssuesTWasDue
	}
	out := when.T(ctx, idioma.Dia(ctx, *m.Due))
	if m.State != "open" {
		return out
	}
	switch {
	case days == 0:
		return out + " " + textos.IssuesTDueToday.T(ctx)
	case days > 0:
		return out + " " + textos.IssuesTDaysLeft.T(ctx, days)
	}
	return out + " " + textos.IssuesTDaysAgo.T(ctx, -days)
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

// milestonePoints es lo hecho en puntos: «12 de 20 puntos · 2 abiertas sin estimar». Vacío si no hay nada que decir.
func milestonePoints(ctx context.Context, m issues.Milestone) string {
	if !m.Estimates || m.PointsTotal == 0 && (m.Unestimated == 0 || m.Total() == 0) {
		return ""
	}
	t := textos.IssuesTPointsProgress.T(ctx, m.PointsDone, m.PointsTotal)
	if m.Unestimated > 0 {
		t += " · " + textos.IssuesTOpenUnestimated.T(ctx, m.Unestimated)
	}
	return t
}

func milestoneChartSummary(ctx context.Context, pts []issues.MilestonePoint) string {
	if len(pts) == 0 {
		return ""
	}
	last := pts[len(pts)-1]
	return textos.IssuesTChartSummary.T(ctx, textos.IssuesTFromTo.T(ctx, idioma.Dia(ctx, pts[0].Day), idioma.Dia(ctx, last.Day)), last.Closed, last.Total)
}
