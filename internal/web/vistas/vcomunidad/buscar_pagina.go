package vcomunidad

import (
	"jighub/internal/community"
	"jighub/internal/web/vistas/vbase"
)

// GlobalSearchVM es el dato de la búsqueda global.
type GlobalSearchVM struct {
	vbase.Page
	Text     string
	Kind     string // todo | proyectos | discusiones | wiki | temas | personas | orgs
	Projects []vbase.CardVM
	People   []vbase.PersonRef
	Orgs     []vbase.PersonRef
	Empty    bool
	Failed   bool // alguna parte no se pudo buscar

	Discussions []DiscussionHitVM
	DiscTotal   int
	DiscProblem string // un filtro que no se entiende, o por qué no se pudo buscar
	Saved       vbase.SavedSearchesVM
	WikiHits    []WikiHitVM
	WikiTotal   int
	Topics      []community.TopicCount
	Counts      map[string]string   // recuento por pestaña; vacío sin texto
	AgentFilter vbase.AgentFilterVM // chip «Ocultar agentes» (agentes_filtro.go); solo afecta a la búsqueda de personas
}
