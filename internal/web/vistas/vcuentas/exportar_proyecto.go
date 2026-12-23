package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
	"time"
)

// ProjectExportVM es la página de exportar el proyecto.
type ProjectExportVM struct {
	vbase.ProjectSettingsVM
	Runs        []ProjectExportRow
	HistoryGoes bool // jigd sabe entregar la historia (puede negarse al preparar el archivo)
}

// ProjectExportRow es una exportación pedida por quien mira.
type ProjectExportRow struct {
	ID      string
	State   string
	Error   string
	Notes   []string // lo que se recortó
	History bool     // se pidió con la historia del código
	Bytes   int64
	Asked   time.Time
	Expires time.Time
}

// Pending dice si hay alguna preparándose: la página se vuelve a pedir mientras tanto.
func (vm ProjectExportVM) Pending() bool {
	for _, x := range vm.Runs {
		if x.State == "queued" || x.State == "running" {
			return true
		}
	}
	return false
}
