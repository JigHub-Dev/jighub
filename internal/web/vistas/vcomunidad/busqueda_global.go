package vcomunidad

import (
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
	"net/url"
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

// globalSearchTabs son las pestañas por tipo, con su recuento cuando ya hay texto.
func globalSearchTabs(vm GlobalSearchVM) []ui.TabItem {
	tabs := []ui.TabItem{
		{Key: "todo", Label: "Todo"},
		{Key: "proyectos", Label: "Proyectos"},
		{Key: "discusiones", Label: "Discusiones"},
		{Key: "wiki", Label: "Wiki"},
		{Key: "temas", Label: "Temas"},
		{Key: "personas", Label: "Personas y agentes"},
		{Key: "orgs", Label: "Organizaciones"},
		{Key: "codigo", Label: "Código"},
		{Key: "cambios", Label: "Cambios"},
	}
	for i := range tabs {
		tabs[i].Href = searchHref(tabs[i].Key, vm.Text)
		if k := tabs[i].Key; k == "todo" || k == "personas" { // el filtro «Ocultar agentes» solo afecta a las personas
			tabs[i].Href = vbase.WithAgentsParam(tabs[i].Href, vm.AgentFilter.On)
		}
		tabs[i].Count = vm.Counts[tabs[i].Key]
		if tabs[i].Key == "codigo" { // tiene su propia página, y no se cuenta: buscar en el código cuesta
			tabs[i].Href = vcodigo.GlobalCodeHref(vm.Text)
		}
		if tabs[i].Key == "cambios" { // igual que Código (cambios_global.go)
			tabs[i].Href = vbase.GlobalChangesHref(vm.Text)
		}
	}
	return tabs
}
