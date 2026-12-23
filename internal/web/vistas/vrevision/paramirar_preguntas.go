package vrevision

import (
	"jighub/internal/web/vistas/vbase"
)

// InboxQuestion es la pregunta que espera tras el aviso elegido.
type InboxQuestion struct {
	vbase.QuestionRow
	Base string // /org/proyecto
	Back string // la lista de «Para mirar» a la que se vuelve, con sus filtros
}
