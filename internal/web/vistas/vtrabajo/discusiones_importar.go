package vtrabajo

import (
	"jighub/internal/migrate"
	"jighub/internal/web/vistas/vbase"
)

type DiscussionImportVM struct {
	Page    vbase.Page
	Base    string
	Problem string
	Result  *migrate.DiscussionZipResult
}
