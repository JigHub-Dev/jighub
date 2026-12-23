package vadmin

import (
	"jighub/internal/web/vistas/vbase"
)

// ProjectSpaceVM es la pantalla.
type ProjectSpaceVM struct {
	PS                vbase.ProjectSettingsVM
	Total             string
	Filas             []EspacioFila
	Stale, Unmeasured bool
	// Free es el apartado «Liberar»; nil si quien mira no puede borrar ejecuciones.
	Free *ProjectFreeVM
}

// ProjectFreeVM es lo que se borraría con lo elegido.
type ProjectFreeVM struct {
	Days      int
	FilesOnly bool
	Summary   string
	Any       bool
}
