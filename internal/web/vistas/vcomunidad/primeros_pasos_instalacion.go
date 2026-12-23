package vcomunidad

import (
	"jighub/internal/web/vistas/vbase"
)

// InstallStep es una cosa que configurar.
type InstallStep struct {
	Key    string
	Title  string
	Body   string // qué pasa si falta
	Check  string // qué dato lo marca como hecho
	Done   bool
	Vars   []string // variables de entorno donde se arregla: solo el nombre
	Action string   // texto del enlace, si se arregla en una página
	Href   string
}

// InstallStepsVM es la página.
type InstallStepsVM struct {
	vbase.Page
	Steps  []InstallStep
	Done   int
	Hidden bool // el aviso del panel está oculto en este navegador
}

// InstallNotice es el aviso del panel: los títulos de lo que falta.
type InstallNotice struct{ Pending []string }
