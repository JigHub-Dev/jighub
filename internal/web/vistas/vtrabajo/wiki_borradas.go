package vtrabajo

import (
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/wiki"
)

type WikiTrashVM struct {
	Page  vbase.Page
	Base  string
	Pages []wiki.Trashed
}
