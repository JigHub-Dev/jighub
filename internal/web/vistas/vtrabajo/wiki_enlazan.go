package vtrabajo

import (
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/wiki"
)

type WikiBacklinksVM struct {
	Page  vbase.Page
	Base  string
	Links wiki.Backlinks
	Edit  bool // quien mira puede actualizar los enlaces
}
