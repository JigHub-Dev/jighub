package vtrabajo

import (
	"github.com/google/uuid"
	"jighub/internal/issues"
	"jighub/internal/web/ui"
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
		return out + " (" + vbase.Plural(days, "día más", "días más") + ")"
	}
	return out + " (hace " + vbase.Plural(-days, "día", "días") + ")"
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
