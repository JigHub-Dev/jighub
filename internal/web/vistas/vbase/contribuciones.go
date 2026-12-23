package vbase

import (
	"jighub/internal/accounts"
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

func contributionSpan(p accounts.ContributionReport) string {
	out := "Del " + p.From.Format(time.DateOnly) + " al " + p.To.Add(-time.Second).Format(time.DateOnly) + " (UTC)"
	if p.Project != "" {
		return out + ", en " + p.Project + "."
	}
	return out + ", en los proyectos de la organización que puedes ver."
}

func contributionWho(a accounts.ContributionAccount) string {
	switch {
	case a.Kind != accounts.ContributionAgent:
		return "Persona"
	case a.Responsible != "":
		return "Agente de @" + a.Responsible
	}
	return "Agente de la organización"
}

// contributionLine son las cifras de un proyecto en una frase; lo que está a cero no se dice.
func contributionLine(n accounts.ContributionCounts) string {
	var out []string
	add := func(v int, one, many string) {
		if v > 0 {
			out = append(out, Plural(v, one, many))
		}
	}
	add(n.Changes, "cambio", "cambios")
	add(n.Reverted, "revertido", "revertidos")
	add(n.ProposalsOpened, "propuesta abierta", "propuestas abiertas")
	add(n.ProposalsMerged, "propuesta unida", "propuestas unidas")
	add(n.Reviews, "revisión", "revisiones")
	add(n.IssuesOpened, "issue abierto", "issues abiertos")
	add(n.IssuesClosed, "issue cerrado", "issues cerrados")
	add(n.Comments, "comentario", "comentarios")
	add(n.Runs, "ejecución", "ejecuciones")
	if n.Tokens > 0 {
		out = append(out, strconv.FormatInt(n.Tokens, 10)+" tokens")
	}
	return strings.Join(out, " · ")
}
