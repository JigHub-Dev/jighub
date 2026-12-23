package vtrabajo

import (
	"jighub/internal/issueload"
	"jighub/internal/web/vistas/vbase"
	"time"
)

// IssueLoadVM es la página de importar un archivo.
type IssueLoadVM struct {
	Page  vbase.Page
	Base  string // /org/proyecto/issues
	Admin bool
	Empty bool
	Runs  []IssueLoadRow
	Names []IssueLoadName // solo para quien mantiene
	Mine  []issueload.Link
}

// IssueLoadRow es un archivo subido.
type IssueLoadRow struct {
	ID          string
	State       string
	Error       string
	Source      string
	ExportedBy  string
	ExportedAt  time.Time
	Asked       time.Time
	Issues      int
	Comments    int
	Neutralised int
	// Untyped entran sin tipo porque aquí no hay uno con ese nombre; UnknownTypes son esos nombres, tal como los dice el archivo.
	Untyped      int
	UnknownTypes []string
	// Images son las imágenes que entran; ImagesLost, las referencias que se quedan sin ella.
	Images     int
	ImagesLost int
	Own        bool // lo subió quien mira: es quien puede confirmarlo
}

// IssueLoadName es un nombre del origen con lo que se sabe de él.
type IssueLoadName struct {
	Name  string
	Total int
	Links []issueload.Link
}

func waitingState(state string) bool {
	return state == "uploaded" || state == "checked" || state == "confirmed"
}

// Pending dice si hay algo en marcha: la página se vuelve a pedir mientras tanto.
func (vm IssueLoadVM) Pending() bool {
	for _, x := range vm.Runs {
		if x.State == "uploaded" || x.State == "confirmed" {
			return true
		}
	}
	return false
}

// CanUpload dice si se enseña el formulario de subida.
func (vm IssueLoadVM) CanUpload() bool {
	for _, x := range vm.Runs {
		if waitingState(x.State) {
			return false
		}
	}
	return vm.Admin && vm.Empty
}
