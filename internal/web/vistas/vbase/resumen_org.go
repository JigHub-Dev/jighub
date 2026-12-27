package vbase

import (
	"context"
	"jighub/internal/community"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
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

func orgPeriodSpan(ctx context.Context, p community.OrgPeriod) string {
	return textos.EnjambreAccesoPeriodoTramo.T(ctx, p.From.Format(time.DateOnly), p.To.Add(-time.Second).Format(time.DateOnly))
}

// orgPeriodTotals dice los totales en una frase.
func orgPeriodTotals(ctx context.Context, c community.OrgPeriodCounts) string {
	return textos.EnjambreAccesoEntraron.T(ctx, c.Landed) +
		textos.EnjambreAccesoTotales.T(ctx, idioma.Numero(ctx, c.Verified), idioma.Numero(ctx, c.Pending), idioma.Numero(ctx, c.Reverted))
}

// orgPeriodLine son las cifras de un proyecto; lo que está a cero no se dice.
func orgPeriodLine(ctx context.Context, c community.OrgPeriodCounts) string {
	out := ""
	add := func(n int, forma idioma.Plural) {
		if n == 0 {
			return
		}
		if out != "" {
			out += " · "
		}
		out += forma.T(ctx, n)
	}
	add(c.Verified, textos.EnjambreAccesoLineaVerdes)
	add(c.Pending, textos.EnjambreAccesoLineaSinProbar)
	add(c.Reverted, textos.EnjambreAccesoLineaRevertidos)
	add(c.IssuesOpened, textos.EnjambreAccesoLineaIssuesAbiertos)
	add(c.IssuesClosed, textos.EnjambreAccesoLineaIssuesCerrados)
	add(c.DiscussionsOpened, textos.EnjambreAccesoLineaDiscusionesAbiertas)
	add(c.DiscussionsClosed, textos.EnjambreAccesoLineaDiscusionesCerradas)
	add(c.Releases, textos.EnjambreAccesoLineaVersiones)
	return out
}
