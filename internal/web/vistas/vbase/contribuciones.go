package vbase

import (
	"context"
	"jighub/internal/accounts"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// OrgContributionsVM es la pantalla.
type OrgContributionsVM struct {
	OrgVM
	Days                  int // 7, 30 o 90; 0 con fechas
	Since, Until, Project string
	Problem               string
	Report                accounts.ContributionReport
}

// href es esta página con el mismo periodo, ceñida a project («» a todos) y, con format, para bajarla.
func (vm OrgContributionsVM) Href(project, format string) string {
	q := url.Values{}
	if vm.Days > 0 {
		q.Set("dias", strconv.Itoa(vm.Days))
	}
	for name, v := range map[string]string{"desde": vm.Since, "hasta": vm.Until, "proyecto": project, "formato": format} {
		if v != "" {
			q.Set(name, v)
		}
	}
	out := "/orgs/" + vm.Org.Slug + "/contribuciones"
	if len(q) > 0 {
		out += "?" + q.Encode()
	}
	return out
}

func contributionSpan(ctx context.Context, p accounts.ContributionReport) string {
	from, to := p.From.Format(time.DateOnly), p.To.Add(-time.Second).Format(time.DateOnly)
	if p.Project != "" {
		return textos.ComunidadGenteContribDelEn.T(ctx, from, to, p.Project)
	}
	return textos.ComunidadGenteContribDelTodos.T(ctx, from, to)
}

func contributionWho(ctx context.Context, a accounts.ContributionAccount) string {
	switch {
	case a.Kind != accounts.ContributionAgent:
		return textos.ComunPersona.T(ctx)
	case a.Responsible != "":
		return textos.ComunidadGenteAgenteDeArroba.T(ctx, a.Responsible)
	}
	return textos.ComunidadGenteAgenteDeLaOrg.T(ctx)
}

// contributionLine son las cifras de un proyecto en una frase; lo que está a cero no se dice.
func contributionLine(ctx context.Context, n accounts.ContributionCounts) string {
	var out []string
	add := func(v int, text idioma.Plural) {
		if v > 0 {
			out = append(out, text.T(ctx, v))
		}
	}
	add(n.Changes, textos.ComunidadGenteNCambios)
	add(n.Reverted, textos.ComunidadGenteNRevertidos)
	add(n.ProposalsOpened, textos.ComunidadGenteNPropAbiertas)
	add(n.ProposalsMerged, textos.ComunidadGenteNPropUnidas)
	add(n.Reviews, textos.ComunidadGenteNRevisiones)
	add(n.IssuesOpened, textos.ComunidadGenteNIssuesAbiertos)
	add(n.IssuesClosed, textos.ComunidadGenteNIssuesCerrados)
	add(n.Comments, textos.ComunidadGenteNComentarios)
	add(n.Runs, textos.ComunidadGenteNEjecuciones)
	if n.Tokens > 0 {
		out = append(out, textos.ComunidadGenteNTokens.T(ctx, strconv.FormatInt(n.Tokens, 10)))
	}
	return strings.Join(out, " · ")
}
