package vcomunidad

import (
	"jighub/internal/web/vistas/vbase"
)

// CommunityVM es la página «Comunidad» de un proyecto: salud (archivos de comunidad), estrellas, observadores y derivados.
type CommunityVM struct {
	vbase.Page
	Ref         vbase.ProjectRef
	Files       []vbase.CFileVM
	Missing     int
	Stars       int
	Stargazers  []vbase.PersonRef
	Watchers    int
	Watching    []vbase.PersonRef
	Forks       int
	CanModerate bool
	OpenReports int // reportes y apelaciones abiertos
	Social      *vbase.SocialVM
	Sanctioned  bool                // quien mira tiene sanciones en el proyecto: se le ofrece su nota y apelar
	AgentFilter vbase.AgentFilterVM // chip «Ocultar agentes» sobre estrellas y observadores (agentes_filtro.go)

	// Estándares de comunidad (comunidad_estandares.go). El resumen «N de M» lo ve solo quien mantiene el proyecto.
	Standards   []StandardVM
	StdDone     int
	StdTotal    int
	ShowSummary bool
	ProfileHref string // el proyecto `perfil` de la organización, si quien mira lo puede ver y no es este
	ProfileName string
	// PathsPending: el índice de rutas (del proyecto o del `perfil` que hereda) no llega a la punta: lo que falta no se sabe aún.
	PathsPending bool
	// No se pudo leer: se dice en su trozo en vez de enseñarlo vacío o como que falta.
	FilesUnread    bool
	StarsUnread    bool
	WatchingUnread bool
	ReportsUnread  bool
	// El saludo a quien llega (saludo.go): solo se enseña a quien mantiene, con dónde verlo y cómo cambiarlo.
	WelcomeHref   string // el archivo, si existe
	WelcomeFrom   string // org/perfil si se hereda
	WelcomeChange string // editarlo o crearlo en la web; vacío si no se puede
}

// CommunityFileVM es un archivo de comunidad mostrado dentro de jighub.
type CommunityFileVM struct {
	vbase.Page
	Ref   vbase.ProjectRef
	File  vbase.CFileVM
	Path  string
	HTML  string
	Tx    uint64
	Files []vbase.CFileVM

	// Heredado del proyecto `perfil` de la organización: se dice de dónde viene.
	Inherited bool
	From      string
	FromHref  string
	// HasProfile: la organización tiene un `perfil` visible (para decir que tampoco lo tiene).
	HasProfile   bool
	ProfileName  string
	PathsPending bool // el índice de rutas no llega a la punta: que no aparezca el archivo no dice que no esté
}
