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
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
)

var didText = map[string]idioma.Texto{
	DidChanges:     textos.ComunidadDominioCreditoCambios,
	DidReviews:     textos.ComunidadDominioCreditoRevisiones,
	DidIssues:      textos.ComunidadDominioCreditoIssues,
	DidDiscussions: textos.ComunidadDominioCreditoDiscusiones,
	DidAnswers:     textos.ComunidadDominioCreditoRespuestas,
}

// ContributorFacts dice en una frase en qué ayudó c.
func ContributorFacts(c Contributor) string { return ContributorFactsIn(enEspanol, c) }

// ContributorFactsIn es ContributorFacts en el idioma de ctx.
func ContributorFactsIn(ctx context.Context, c Contributor) string {
	out := make([]string, 0, len(c.Does)+1)
	for _, k := range c.Does {
		out = append(out, didText[k].T(ctx))
	}
	if len(c.Recognized) > 0 {
		out = append(out, textos.ComunidadDominioCreditoAMano.T(ctx, CreditNamesIn(ctx, c.Recognized)))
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

// CreditsMarkdown arma el archivo de créditos de p (name: org/proyecto) tal como lo puede ver actor, en español.
func (s *Service) CreditsMarkdown(ctx context.Context, actor authz.Actor, p store.Project, name string) (string, error) {
	return s.creditsMarkdown(ctx, enEspanol, actor, p, name)
}

// CreditsMarkdownIn es CreditsMarkdown en el idioma de ctx.
func (s *Service) CreditsMarkdownIn(ctx context.Context, actor authz.Actor, p store.Project, name string) (string, error) {
	return s.creditsMarkdown(ctx, ctx, actor, p, name)
}

// creditsMarkdown escribe el archivo en el idioma de lang.
func (s *Service) creditsMarkdown(ctx, lang context.Context, actor authz.Actor, p store.Project, name string) (string, error) {
	from, to := ContributorWindow(0, time.Now())
	found, err := s.Contributors(ctx, actor, p, from, to)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString(textos.ComunidadDominioCreditosTitulo.T(lang, creditsText(name)) + "\n\n" + textos.ComunidadDominioCreditosIntro.T(lang) + "\n")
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
					who += textos.ComunidadDominioCreditosAgente.T(lang)
				case c.ResponsibleKind == "org":
					who += textos.ComunidadDominioCreditosAgenteDeOrg.T(lang, creditsText(c.Responsible))
				case c.Responsible != "":
					who += textos.ComunidadDominioCreditosAgenteDe.T(lang, creditsText(c.Responsible))
				}
			}
			b.WriteString("- " + who + ": " + ContributorFactsIn(lang, c) + "\n")
		}
	}
	list(textos.ComunidadDominioCreditosPersonas.T(lang), found.People)
	list(textos.ComunAgentes.T(lang), found.Agents)
	if found.Unnamed > 0 {
		b.WriteString("\n" + textos.ComunidadDominioCreditosSinPerfil.T(lang) + "\n")
	}
	if found.Unlinked {
		b.WriteString("\n" + textos.ComunidadDominioCreditosSinVincular.T(lang) + "\n")
	}
	if found.Truncated {
		b.WriteString("\n" + textos.ComunidadDominioCreditosHayMas.T(lang) + "\n")
	}

	rows, err := s.pool.Query(ctx, `SELECT advisory_title, advisory_credit FROM security_reports
		WHERE project_id = $1 AND state = 'publicado' AND advisory_credit <> '' ORDER BY published_at, id LIMIT 500`, p.ID)
	if err != nil {
		return "", err
	}
	advisories, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
		var title, credit string
		err := row.Scan(&title, &credit)
		return "- " + textos.ComunidadDominioCreditosReporto.T(lang, creditsText(title), creditsText(credit)) + "\n", err
	})
	if err != nil {
		return "", err
	}
	if len(advisories) > 0 {
		b.WriteString("\n## " + textos.ComunidadDominioCreditosAvisos.T(lang) + "\n\n" + strings.Join(advisories, ""))
	}
	if len(found.People) == 0 && len(found.Agents) == 0 && found.Unnamed == 0 && len(advisories) == 0 {
		b.WriteString("\n" + textos.ComunidadDominioCreditosNadie.T(lang) + "\n")
	}
	return b.String(), nil
}
