package vtrabajo

import (
	"jighub/internal/migrate"
	"jighub/internal/web/vistas/vbase"
)

type WikiImportVM struct {
	Page    vbase.Page
	Base    string
	Problem string
	Result  *migrate.WikiZipResult
}
