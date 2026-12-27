package community

// Lo que un proyecto público enseña fuera de jighub (docs/COMUNIDAD-WEB.md, «Feeds» e «Insignia»): las insignias para su
// README, con el texto para copiar, y sus feeds Atom. Son direcciones fijas; lo usan la web y la API (y con ella `jh` y MCP).

import (
	"context"
	"strings"

	"jighub/internal/textos"
)

// ReadmeShield es una insignia SVG que se pega en un README.
type ReadmeShield struct {
	Key      string `json:"key"` // verificacion | version | tareas
	Title    string `json:"title"`
	Image    string `json:"image"`
	Link     string `json:"link"`
	Markdown string `json:"markdown"`
}

// ProjectFeed es un feed Atom de un proyecto.
type ProjectFeed struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	URL   string `json:"url"`
}

// markdownAlt quita de un nombre lo que rompería el texto alternativo de una imagen en markdown.
var markdownAlt = strings.NewReplacer("[", "", "]", "", "\\", "", "\r", " ", "\n", " ")

func shield(key, title, image, link string) ReadmeShield {
	return ReadmeShield{Key: key, Title: title, Image: image, Link: link,
		Markdown: "[![" + markdownAlt.Replace(title) + "](" + image + ")](" + link + ")"}
}

// ReadmeShields son las insignias de un proyecto. base es la dirección pública del proyecto, sin barra final; name, su nombre.
// Sin issues no hay insignia de tareas.
func ReadmeShields(base, name string, issuesOn bool) []ReadmeShield {
	return ReadmeShieldsIn(enEspanol, base, name, issuesOn)
}

// ReadmeShieldsIn es ReadmeShields en el idioma de ctx.
func ReadmeShieldsIn(ctx context.Context, base, name string, issuesOn bool) []ReadmeShield {
	out := []ReadmeShield{
		shield("verificacion", textos.ComunidadDominioEscudoTronco.T(ctx, name), base+"/insignia/verde.svg", base+"/tronco"),
		shield("version", textos.ComunidadDominioEscudoVersion.T(ctx, name), base+"/insignia/version.svg", base+"/versiones/ultima"),
	}
	if issuesOn {
		out = append(out, shield("tareas", textos.ComunidadDominioEscudoTareas.T(ctx, name), base+"/insignia/tareas.svg", base+"/contribuir"))
	}
	return out
}

// ProjectFeeds son los feeds de un proyecto; los de una sección apagada no salen.
func ProjectFeeds(base string, issuesOn, discussionsOn, wikiOn bool) []ProjectFeed {
	out := []ProjectFeed{
		{Key: "cambios", Title: "Cambios del tronco", URL: base + "/tronco.atom"}, // idioma: no
		{Key: "verificado", Title: "Actividad verificada", URL: base + "/tronco.atom?verificado=1"},
		{Key: "versiones", Title: "Versiones", URL: base + "/versiones.atom"}, // idioma: no
	}
	if wikiOn {
		out = append(out, ProjectFeed{Key: "wiki", Title: "Wiki", URL: base + "/wiki.atom"})
	}
	if discussionsOn {
		out = append(out, ProjectFeed{Key: "discusiones", Title: "Discusiones", URL: base + "/discusiones.atom"})
	}
	if issuesOn {
		out = append(out,
			ProjectFeed{Key: "para-empezar", Title: "Issues para empezar", URL: base + "/para-empezar.atom"},              // idioma: no
			ProjectFeed{Key: "para-agentes", Title: "Issues para agentes", URL: base + "/para-empezar.atom?para=agentes"}) // idioma: no
	}
	return out
}
