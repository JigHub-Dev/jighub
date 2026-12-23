package vcodigo

import (
	"jighub/internal/autoria"
	"jighub/internal/web/vistas/vbase"
)

// DeletedVM es la página de archivos borrados de una carpeta.
type DeletedVM struct {
	// Find es lo que se busca en las rutas (?q=).
	Find string
	vbase.Page
	L     vbase.CodeLinks
	Path  string
	Rows  []autoria.DeletedFile
	Older string // dirección de la página siguiente
	// CanRestore: quien mira puede dejar el archivo como estaba (code_restaurar.go).
	CanRestore bool
	Pending    bool
}

func DeletedHref(base, rel string) string {
	if rel == "" {
		return base + "/borrados"
	}
	return base + "/borrados/" + vbase.EscPath(rel)
}
