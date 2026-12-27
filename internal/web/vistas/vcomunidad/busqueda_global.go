package vcomunidad

import (
	"context"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
	"net/url"
	"slices"
	"time"
)

const (
	SearchPeopleLimit = 20
	SearchOrgsLimit   = 10
	SearchTopicsLimit = 30
	SearchDiscsAll    = 25 // en su pestaña
	SearchDiscsTodo   = 6  // en «Todo»; el resto, tras el enlace «Ver las N discusiones»
	searchTopicsTodo  = 12
	SearchWikiAll     = 25 // en su pestaña
	SearchWikiTodo    = 6
)

// DiscussionHitVM es una discusión en los resultados.
type DiscussionHitVM struct {
	Href, Title, Where, Category, Author, Snippet string
	AuthorAgent                                   bool
	At                                            time.Time
}

// WikiHitVM es una página de wiki en los resultados.
type WikiHitVM struct{ Href, Title, Where, Snippet string }

// searchHref arma la dirección de una pestaña de la búsqueda; el texto va escapado.
func searchHref(kind, text string) string {
	v := url.Values{}
	if kind != "" && kind != "todo" {
		v.Set("tipo", kind)
	}
	v.Set("q", text)
	return "/buscar?" + v.Encode()
}

// issuesSearchHref lleva a la lista de todos los issues, que busca en título, texto y comentarios.
func issuesSearchHref(text string) string {
	if text == "" {
		return "/issues"
	}
	return "/issues?" + url.Values{"q": {text}}.Encode()
}

// globalSearchTabs son las pestañas por tipo, con su recuento cuando ya hay texto.
func globalSearchTabs(ctx context.Context, vm GlobalSearchVM) []ui.TabItem {
	tabs := []ui.TabItem{
		{Key: "todo", Label: textos.ComunTodo.T(ctx)},
		{Key: "proyectos", Label: textos.ComunProyectos.T(ctx)},
		{Key: "discusiones", Label: textos.ComunidadPortalBuscarDiscusiones.T(ctx)},
		{Key: "wiki", Label: "Wiki"}, // idioma: no
		{Key: "temas", Label: textos.ComunidadPortalBuscarTemas.T(ctx)},
		{Key: "personas", Label: textos.ComunidadPortalBuscarPersonasAgentes.T(ctx)},
		{Key: "orgs", Label: textos.ComunOrganizaciones.T(ctx)},
		{Key: "issues", Label: "Issues"}, // idioma: no
		{Key: "codigo", Label: textos.ComunCodigo.T(ctx)},
		{Key: "cambios", Label: textos.ComunCambios.T(ctx)},
	}
	for i := range tabs {
		tabs[i].Href = searchHref(tabs[i].Key, vm.Text)
		if k := tabs[i].Key; k == "todo" || k == "personas" { // el filtro «Ocultar agentes» solo afecta a las personas
			tabs[i].Href = vbase.WithAgentsParam(tabs[i].Href, vm.AgentFilter.On)
		}
		tabs[i].Count = vm.Counts[tabs[i].Key]
		if tabs[i].Key == "issues" { // tiene su propia página, como Código
			tabs[i].Href = issuesSearchHref(vm.Text)
		}
		if tabs[i].Key == "codigo" { // tiene su propia página, y no se cuenta: buscar en el código cuesta
			tabs[i].Href = vcodigo.GlobalCodeHref(vm.Text)
		}
		if tabs[i].Key == "cambios" { // igual que Código (cambios_global.go)
			tabs[i].Href = vbase.GlobalChangesHref(vm.Text)
		}
	}
	if vm.Page.User == nil { // buscar en el código y en los cambios pide cuenta: sin ella no se ofrece
		tabs = slices.DeleteFunc(tabs, func(t ui.TabItem) bool { return t.Key == "codigo" || t.Key == "cambios" })
	}
	return tabs
}
