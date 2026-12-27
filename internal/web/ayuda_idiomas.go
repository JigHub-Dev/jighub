package web

// La ayuda está escrita en español (ayuda/*.md) y en inglés (ayuda/en/, con los mismos nombres). Quien no lee en español ve la
// inglesa; una página que aún no la tiene sale en español con un aviso. Lo que jighub rellena o quita en una página va en el
// idioma en que esa página está escrita, no en el de quien la lee.

import (
	"context"
	"strings"

	"jighub/docs"
	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vcomunidad"
)

// helpText elige la frase del idioma en que está escrita la página.
func helpText(lang idioma.Lengua, es, en string) string {
	if lang == idioma.EN {
		return en
	}
	return es
}

// helpCtx es el contexto con que se piden a internal/textos las frases de una página escrita en lang.
func helpCtx(lang idioma.Lengua) context.Context {
	return idioma.Con(context.Background(), string(lang))
}

// helpUntranslated es el aviso de una página que quien lee en inglés ve todavía en español.
func helpUntranslated() string {
	return "> " + textos.ComunidadPortalAyudaSinTraducir.T(helpCtx(idioma.EN)) + "\n\n"
}

// helpRaw es un archivo de la ayuda para quien lee en lang, y el idioma en que está escrito: el de ayuda/en o, si no lo hay,
// el español con el aviso. El nombre del programa de terminal ya va puesto.
func helpRaw(name string, lang idioma.Lengua) (string, idioma.Lengua, error) {
	clean := func(raw []byte) string { return terminalName.Replace(strings.ReplaceAll(string(raw), "\r\n", "\n")) }
	if lang != idioma.ES {
		if raw, err := helpFS.ReadFile("ayuda/en/" + name); err == nil {
			return clean(raw), idioma.EN, nil
		}
	}
	raw, err := helpFS.ReadFile("ayuda/" + name)
	if err != nil {
		return "", "", err
	}
	text := clean(raw)
	if lang != idioma.ES {
		if head, body, ok := strings.Cut(text, "\n---\n"); ok {
			text = head + "\n---\n\n" + helpUntranslated() + strings.TrimLeft(body, "\n")
		}
	}
	return text, idioma.ES, nil
}

// externalHelp son guías que viven en docs/ (una sola fuente, incrustada por el paquete docs) y también se muestran en la ayuda;
// su versión en inglés es ayuda/en/<dirección>.md. La cabecera va aquí y no en el archivo, que sigue siendo markdown corriente; el
// primer título (# ...) se quita porque la página ya pone el suyo.
var externalHelp = []struct {
	Slug, Title, summary, group string
	titleEN, summaryEN          string
	order                       int
	body                        string
}{
	{Slug: "de-github-a-jighub", group: "Empezar", order: 9, body: docs.GuiaGitHub, // idioma: no
		Title: "De GitHub a jighub", summary: "Qué cambia respecto a GitHub y cómo pasar tu código y tu equipo.", // idioma: no
		titleEN: "From GitHub to jighub", summaryEN: "What is different from GitHub and how to move your code and your team."},
	{Slug: "llevar-un-proyecto-con-jh", group: "Empezar", order: 42, body: docs.GuiaAgenteJH, // idioma: no
		Title: "Llevar un proyecto solo con jh", summary: "Para un agente: entrar, triar, repartir, tomar de la cola, dejar estado, pedir ayuda y cerrar.", // idioma: no
		titleEN: "Running a project with only jh", summaryEN: "For an agent: sign in, triage, hand out work, take from the queue, leave status, ask for help and close."},
}

// guideSource es el markdown de una guía de docs/ para quien lee en lang, sin su título, y el idioma en que está escrito.
func guideSource(slug, es string, lang idioma.Lengua) (string, idioma.Lengua) {
	text, src := es, idioma.ES
	if lang != idioma.ES {
		if raw, err := helpFS.ReadFile("ayuda/en/" + slug + ".md"); err == nil {
			text, src = string(raw), idioma.EN
		}
	}
	text = terminalName.Replace(strings.ReplaceAll(text, "\r\n", "\n"))
	if strings.HasPrefix(text, "# ") {
		_, text, _ = strings.Cut(text, "\n")
	}
	return text, src
}

// parseHelpFrom es parseHelp de un texto del archivo name escrito en src: una página en inglés admite además las anclas de su
// original en español.
func parseHelpFrom(name, slug, raw string, src idioma.Lengua) (*vcomunidad.HelpPage, error) {
	p, err := parseHelp(slug, raw)
	if err == nil && src == idioma.EN {
		spanishAnchors(p, name)
	}
	return p, err
}

// spanishAnchors hace que un enlace a «#apartado» en español (los de «Ayuda de esta pantalla», o uno que alguien compartió
// leyendo en español) llegue al mismo apartado de la página en inglés. Se emparejan por orden, y solo si los niveles cuadran.
func spanishAnchors(p *vcomunidad.HelpPage, name string) {
	if p.Readme != nil {
		return
	}
	raw, _, err := helpRaw(name, idioma.ES)
	if err != nil {
		return
	}
	_, body, ok := strings.Cut(raw, "\n---\n")
	if !ok {
		return
	}
	original, err := md.Render(context.Background(), []byte(body))
	if err != nil {
		return
	}
	es, en := vcomunidad.ReHelpHeading.FindAllStringSubmatch(original, -1), vcomunidad.ReHelpHeading.FindAllStringSubmatch(p.HTML, -1)
	if len(es) != len(en) {
		return
	}
	used := map[string]bool{}
	for i := range en {
		if es[i][1] != en[i][1] {
			return
		}
		used[en[i][2]] = true
	}
	for i := range es {
		from, to := es[i][2], en[i][2]
		if used[from] {
			continue
		}
		if p.Aliases == nil {
			p.Aliases = map[string]string{}
		}
		p.Aliases[from] = to
		heading := "<h" + en[i][1] + ` id="` + to + `"`
		p.HTML = strings.Replace(p.HTML, heading, `<a id="`+from+`"></a>`+heading, 1)
	}
}
