package vtrabajo

import (
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/wiki"
)

type WikiLinksVM struct {
	Page   vbase.Page
	Base   string
	Report wiki.LinkReport
	Edit   bool
}
