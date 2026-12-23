package vtrabajo

import (
	"jighub/internal/web/vistas/vbase"
	"time"
)

// IssueExportVM es la página de exportar.
type IssueExportVM struct {
	Page vbase.Page
	Base string // /org/proyecto/issues
	Runs []IssueExportRow
}

// IssueExportRow es una exportación pedida por quien mira.
type IssueExportRow struct {
	ID       string
	State    string
	Error    string
	Issues   int
	Comments int
	Bytes    int64
	Asked    time.Time
	Expires  time.Time
	// Images van en el archivo; ImagesLeft son las de los textos que no van.
	Images     int
	ImagesLeft int
}

// Pending dice si hay alguna preparándose: la página se vuelve a pedir mientras tanto.
func (vm IssueExportVM) Pending() bool {
	for _, x := range vm.Runs {
		if x.State == "queued" || x.State == "running" {
			return true
		}
	}
	return false
}
