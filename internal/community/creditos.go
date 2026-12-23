package community

// Los créditos de un proyecto en un archivo Markdown descargable: quién contribuye desde siempre (incluida la ayuda reconocida a
// mano, reconocidas.go) y a quién se nombró en los avisos de seguridad publicados. Las reglas de quién sale son las de
// Contributors; quien llama ya comprobó que actor puede leer el proyecto. Sin cifras por persona, sin orden por mérito y sin caché.

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/store"
)

var didText = map[string]string{
	DidChanges:     "escribió cambios",
	DidReviews:     "revisó",
	DidIssues:      "abrió issues",
	DidDiscussions: "abrió discusiones",
	DidAnswers:     "respondió preguntas",
}

// ContributorFacts dice en una frase en qué ayudó c.
func ContributorFacts(c Contributor) string {
	out := make([]string, 0, len(c.Does)+1)
	for _, k := range c.Does {
		out = append(out, didText[k])
	}
	if len(c.Recognized) > 0 {
		out = append(out, "reconocido a mano: "+CreditNames(c.Recognized))
	}
	return strings.Join(out, ", ")
}

var creditsEscape = strings.NewReplacer(`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "#", `\#`, "!", `\!`,
	"|", `\|`, "~", `\~`, "$", `\$`, "&", "&amp;", "<", "&lt;", ">", "&gt;")

// creditsText deja un nombre o un título en una línea, sin caracteres ocultos y como texto literal: lo escribió otra persona.
func creditsText(s string) string {
	s, _ = issues.VisibleLine(s)
	return creditsEscape.Replace(s)
}

// CreditsFileName es el nombre con el que se baja el archivo.
func CreditsFileName(slug string) string { return "creditos-" + slug + ".md" }

// CreditsMarkdown arma el archivo de créditos de p (name: org/proyecto) tal como lo puede ver actor.
func (s *Service) CreditsMarkdown(ctx context.Context, actor authz.Actor, p store.Project, name string) (string, error) {
	from, to := ContributorWindow(0, time.Now())
	found, err := s.Contributors(ctx, actor, p, from, to)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("# Créditos de " + creditsText(name) + "\n\nQuién ayudó en este proyecto, por orden alfabético: cuánto hizo cada cual no se cuenta.\n")
	list := func(title string, all []Contributor) {
		if len(all) == 0 {
			return
		}
		b.WriteString("\n## " + title + "\n\n")
		for _, c := range all {
			who := "@" + creditsText(c.Handle)
			if c.DisplayName != "" && c.DisplayName != c.Handle {
				who = creditsText(c.DisplayName) + " (" + who + ")"
			}
			if c.Kind == "agent" {
				switch {
				case c.ResponsibleHidden:
					who += ", agente"
				case c.ResponsibleKind == "org":
					who += ", agente de " + creditsText(c.Responsible)
				case c.Responsible != "":
					who += ", agente de @" + creditsText(c.Responsible)
				}
			}
			b.WriteString("- " + who + ": " + ContributorFacts(c) + "\n")
		}
	}
	list("Personas", found.People)
	list("Agentes", found.Agents)
	if found.Unnamed > 0 {
		b.WriteString("\nAdemás ayudaron cuentas que no publican su perfil.\n")
	}
	if found.Unlinked {
		b.WriteString("\nHay cambios que no están vinculados a ninguna cuenta: quien los hizo no sale aquí.\n")
	}
	if found.Truncated {
		b.WriteString("\nHay más cuentas de las que caben en este archivo.\n")
	}

	rows, err := s.pool.Query(ctx, `SELECT advisory_title, advisory_credit FROM security_reports
		WHERE project_id = $1 AND state = 'publicado' AND advisory_credit <> '' ORDER BY published_at, id LIMIT 500`, p.ID)
	if err != nil {
		return "", err
	}
	advisories, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
		var title, credit string
		err := row.Scan(&title, &credit)
		return "- " + creditsText(title) + ": lo reportó " + creditsText(credit) + "\n", err
	})
	if err != nil {
		return "", err
	}
	if len(advisories) > 0 {
		b.WriteString("\n## Avisos de seguridad\n\n" + strings.Join(advisories, ""))
	}
	if len(found.People) == 0 && len(found.Agents) == 0 && found.Unnamed == 0 && len(advisories) == 0 {
		b.WriteString("\nTodavía no hay a quién nombrar.\n")
	}
	return b.String(), nil
}
