package vbase

import (
	"jighub/internal/community"
	"jighub/internal/store"
	"strconv"
	"time"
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
func (vm OrgPeriodVM) Query() string {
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
